package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func writeJSONHTTP(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func openBrowser(url string) {
	if os.Getenv("RBM_NO_BROWSER") == "1" {
		return
	}
	switch osName() {
	case "darwin":
		exec.Command("open", url).Start()
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}

// Lifecycle: the app has no window of its own -- the browser tab IS the UI.
// The page heartbeats /api/ping every 3s; once armed (first ping seen), the
// watchdog exits the process ~15s after the last tab closes, unless an
// export/import/scan is running. If no browser ever connects, exit after 5 min.
var lastPing atomic.Int64

var activeOps atomic.Int32

func watchdog() {
	start := time.Now()
	for {
		time.Sleep(5 * time.Second)
		lp := lastPing.Load()
		if activeOps.Load() > 0 {
			continue
		}
		if lp == 0 {
			if time.Since(start) > 5*time.Minute {
				fmt.Println("No browser connected for 5 minutes -- exiting.")
				os.Exit(0)
			}
			continue
		}
		if time.Since(time.Unix(lp, 0)) > 15*time.Second {
			fmt.Println("Browser tab closed -- exiting.")
			os.Exit(0)
		}
	}
}

var fixMu sync.Mutex

// fixpathsHandler runs the same repair flow as `fixpaths` on the command line.
// POST only (it can change files). The page's Confirm box is the user's "yes";
// there is no stdin, so without it a real repair never starts.
func fixpathsHandler(osn, home, appdata string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		activeOps.Add(1)
		defer activeOps.Add(-1)
		var b struct{ DryRun, Confirm bool }
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fl, _ := w.(http.Flusher)
		cb := func(s string) {
			io.WriteString(w, s+"\n")
			if fl != nil {
				fl.Flush()
			}
		}
		if !b.DryRun && !b.Confirm {
			cb("Please confirm the repair first.")
			return
		}
		fixMu.Lock()
		defer fixMu.Unlock()
		runFixFlow(osn, home, appdata, fixOpts{DryRun: b.DryRun, Yes: b.Confirm}, strings.NewReader(""), cb)
	}
}

// apiRequestAllowed is the guard for /api/: only the page we served may call
// it. Host must be the listener's own address (stops DNS rebinding), an Origin
// header, if sent, must be this page's origin, and a request the browser marks
// cross-site is refused. A plain GET from the page sends no Origin; a POST sends ours.
func apiRequestAllowed(addr, host string, h http.Header) bool {
	if !strings.EqualFold(host, addr) {
		return false
	}
	if vals, present := h["Origin"]; present {
		for _, v := range vals {
			if v != "http://"+addr {
				return false
			}
		}
	}
	return !strings.EqualFold(h.Get("Sec-Fetch-Site"), "cross-site")
}

// guardAPI wraps the whole mux: /api/ requests must pass apiRequestAllowed (403 otherwise).
func guardAPI(addr string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && !apiRequestAllowed(addr, r.Host, r.Header) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var scanMu sync.Mutex

var lastRoots []RBRoot

var lastAppVer string

// appHandler is the whole web app: every route, wrapped in the /api/ guard.
// addr is the listener's own address ("127.0.0.1:port").
func appHandler(osn, home, appdata, addr string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/assets/finessed.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(finessedPNG)
	})
	mux.HandleFunc("/assets/unicornus.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(unicornusPNG)
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(unicornusPNG)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, indexHTML)
	})
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		lastPing.Store(time.Now().Unix())
		io.WriteString(w, "ok")
	})
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "bye")
		go func() { time.Sleep(300 * time.Millisecond); os.Exit(0) }()
	})
	mux.HandleFunc("/api/defaults", func(w http.ResponseWriter, r *http.Request) {
		writeJSONHTTP(w, map[string]interface{}{"os": osn, "home": home,
			"desktop": filepath.Join(home, "Desktop"), "version": VERSION,
			"sep": string(os.PathSeparator)})
	})
	mux.HandleFunc("/api/ls", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		if p == "" {
			p = home
		}
		dirs := []string{}
		backups := []string{}
		if ents, err := os.ReadDir(p); err == nil {
			for _, e := range ents {
				if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
					if strings.HasPrefix(e.Name(), "RekordboxBackup_") {
						backups = append(backups, e.Name())
					} else {
						dirs = append(dirs, e.Name())
					}
				}
			}
		}
		sort.Strings(dirs)
		sort.Strings(backups)
		writeJSONHTTP(w, map[string]interface{}{"path": p, "parent": filepath.Dir(p),
			"sep": string(os.PathSeparator), "dirs": dirs, "backups": backups})
	})
	mux.HandleFunc("/api/drives", func(w http.ResponseWriter, r *http.Request) {
		writeJSONHTTP(w, map[string]interface{}{"drives": driveRoots(), "sep": string(os.PathSeparator)})
	})
	mux.HandleFunc("/api/scan", func(w http.ResponseWriter, r *http.Request) {
		activeOps.Add(1)
		defer activeOps.Add(-1)
		roots, appVer, warns := rekordboxRootsFrom(osn, home, appdata)
		if rbRunning() {
			warns = append([]string{"rekordbox looks like it is RUNNING — close it before exporting for a fully consistent backup"}, warns...)
		}
		scanMu.Lock()
		lastRoots = roots
		lastAppVer = appVer
		scanMu.Unlock()
		writeJSONHTTP(w, map[string]interface{}{"os": osn, "appVer": appVer,
			"running": rbRunning(), "roots": roots, "warnings": warns,
			"pathIssues": len(settingsHealthWarnings(osn, home, appdata)) > 0})
	})
	mux.HandleFunc("/api/fixpaths", fixpathsHandler(osn, home, appdata))
	mux.HandleFunc("/api/musicscan/start", func(w http.ResponseWriter, r *http.Request) {
		scanMu.Lock()
		excl := []string{}
		for _, rt := range lastRoots {
			if rt.Exists {
				excl = append(excl, rt.Path)
			}
		}
		scanMu.Unlock()
		if startMusicScan(osn, home, excl) {
			writeJSONHTTP(w, map[string]interface{}{"ok": true})
		} else {
			writeJSONHTTP(w, map[string]interface{}{"ok": false, "reason": "already running"})
		}
	})
	mux.HandleFunc("/api/musicscan/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSONHTTP(w, musicScanSnapshot())
	})
	mux.HandleFunc("/api/musicscan/addfolder", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Path string }
		json.NewDecoder(r.Body).Decode(&b)
		if !isDir(b.Path) {
			writeJSONHTTP(w, map[string]interface{}{"error": "not a folder"})
			return
		}
		n, bytes := audioStats(b.Path)
		writeJSONHTTP(w, map[string]interface{}{"folder": MusicFolder{Path: b.Path, Bytes: bytes, Files: n}})
	})
	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		activeOps.Add(1)
		defer activeOps.Add(-1)
		var b struct {
			OutDir string
			Music  []MusicFolder
		}
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fl, _ := w.(http.Flusher)
		cb := func(s string) {
			io.WriteString(w, s+"\n")
			if fl != nil {
				fl.Flush()
			}
		}
		defer func() {
			if rec := recover(); rec != nil {
				cb(fmt.Sprintf("ERROR: %v", rec))
			}
		}()
		if b.OutDir == "" {
			cb("Please choose where to save the backup.")
			return
		}
		scanMu.Lock()
		roots, appVer := lastRoots, lastAppVer
		scanMu.Unlock()
		if roots == nil {
			roots, appVer, _ = rekordboxRootsFrom(osn, home, appdata)
		}
		music := []MusicFolder{}
		for _, m := range b.Music {
			if isDir(m.Path) {
				music = append(music, m)
			} else {
				cb("  WARNING: music folder not found, skipping: " + m.Path)
			}
		}
		exportRB(roots, music, b.OutDir, osn, home, appVer, cb)
	})
	mux.HandleFunc("/api/import", func(w http.ResponseWriter, r *http.Request) {
		activeOps.Add(1)
		defer activeOps.Add(-1)
		var b struct {
			PkgDir, MasterExtDest string
			DryRun, Confirm       bool
		}
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fl, _ := w.(http.Flusher)
		cb := func(s string) {
			io.WriteString(w, s+"\n")
			if fl != nil {
				fl.Flush()
			}
		}
		defer func() {
			if rec := recover(); rec != nil {
				cb(fmt.Sprintf("ERROR: %v", rec))
			}
		}()
		if b.PkgDir == "" {
			cb("Please pick the backup folder (RekordboxBackup_…).")
			return
		}
		if !b.DryRun && !b.Confirm {
			cb("Please tick the confirmation checkbox first — a real restore overwrites files and can't be undone.")
			return
		}
		importRB(b.PkgDir, b.MasterExtDest, osn, home, appdata, "", b.DryRun, cb)
	})
	return guardAPI(addr, mux)
}

func runUI() {
	home, _ := os.UserHomeDir()
	osn := osName()
	appdata := appDataDir(osn, home)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println("cannot start:", err)
		return
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Println(TOOL, VERSION, "running at", url)
	go watchdog()
	openBrowser(url)
	http.Serve(ln, appHandler(osn, home, appdata, ln.Addr().String()))
}

const indexHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Rekordbox Migrator</title><link rel="icon" type="image/png" href="/assets/unicornus.png">
<style>
body{font-family:-apple-system,Segoe UI,Arial,sans-serif;margin:0;background:#1d1f23;color:#e6e6e6}
.wrap{max-width:860px;margin:0 auto;padding:18px 18px 26px}
h1{font-size:21px;margin:0}.sub{color:#9aa0a6;font-size:13px;margin:3px 0 14px}
.tabs{display:flex;gap:8px;margin-bottom:6px}
.tab{padding:8px 16px;border-radius:9px;background:#2a2d31;cursor:pointer;font-weight:600;font-size:13px}
.tab.active{background:#d97757;color:#1d1f23}
.intro{font-size:13px;color:#c2c7cd;background:#23262b;border:1px solid #2f333a;border-radius:8px;padding:9px 11px;margin:11px 0}
.row{display:flex;align-items:center;margin:11px 0 2px;gap:8px}
.row label{width:180px;font-size:13px;color:#e6e6e6;font-weight:600}
.row input[type=text]{flex:1;padding:8px;border-radius:6px;border:1px solid #3a3d42;background:#15171a;color:#e6e6e6}
.help{font-size:12px;color:#9aa0a6;margin:0 0 4px 188px;line-height:1.5}
.ex{color:#d9a07a}
button{padding:9px 16px;border:0;border-radius:8px;background:#d97757;color:#1d1f23;font-weight:700;cursor:pointer}
button.sec{background:#2a2d31;color:#cfd3d7;font-weight:600}
button:disabled{opacity:.4;cursor:not-allowed}
.chk{margin:10px 0 2px;font-size:14px}.chkhelp{font-size:12px;color:#9aa0a6;margin:0 0 4px 24px;line-height:1.5}
.tsect{margin-top:14px;font-weight:700;color:#cfd3d7;border-bottom:1px solid #333;padding-bottom:2px}
.tfold{display:flex;gap:6px;align-items:center;margin-left:4px;padding:2px 0;font-size:13px}.tfold span.nm{word-break:break-all}.tfold .sz{margin-left:auto;color:#9aa0a6;font-size:12px;white-space:nowrap}
.hide{display:none}
pre{background:#0e1013;border:1px solid #2a2d31;border-radius:8px;padding:10px;height:190px;overflow:auto;font-size:12px;white-space:pre-wrap;margin-top:12px}
#picker{position:fixed;inset:0;background:rgba(0,0,0,.5);display:none;align-items:center;justify-content:center}
#pbox{background:#1d1f23;border:1px solid #3a3d42;border-radius:10px;width:600px;max-height:74vh;display:flex;flex-direction:column}
#plist{overflow:auto;padding:6px}.pitem{padding:7px 10px;border-radius:6px;cursor:pointer;font-size:13px}.pitem:hover{background:#2a2d31}
.topbar{position:sticky;top:0;z-index:50;background:#1d1f23;border-bottom:1px solid #2a2d31;color:#7e848b;padding:10px 0}.tbinner{position:relative;max-width:860px;margin:0 auto;padding:0 18px;display:grid;grid-template-columns:1fr auto;align-items:center;column-gap:20px}.topbar .hcenter{text-align:center;justify-self:center}.topbar .powered{display:flex;flex-direction:column;align-items:center;gap:4px;justify-self:end}.topbar h1{font-size:20px;margin:0;color:#e6e6e6}.quitbtn{position:absolute;top:10px;right:16px;color:#7e848b;font-size:12px;text-decoration:none;border:1px solid #2a2d31;border-radius:6px;padding:3px 8px}.quitbtn:hover{color:#e6e6e6;border-color:#555}.topbar .ver{font-size:11px;color:#7e848b;margin-top:2px;letter-spacing:.3px}.topbar .sub{color:#9aa0a6;font-size:13px;margin:2px 0 6px}.topbar .cred{font-size:12px;color:#7e848b;line-height:1.55}.topbar .hlogos{display:flex;align-items:center;gap:14px;justify-content:center}.topbar .hlogos a{display:inline-flex;align-items:center}
.topbar .hlogos img{height:75px;width:auto;opacity:.95}.topbar .hlogos .ic{height:69px}.gated{opacity:.4;pointer-events:none;filter:grayscale(.35)}.scanbtn{background:#d97757}.bar{height:14px;background:#2a2d31;border-radius:8px;overflow:hidden;margin:10px 0;display:none}.bar>i{display:block;height:100%;width:0;background:#d97757;transition:width .2s}.scanline{font-size:12px;color:#9aa0a6}.sizebadge{font-weight:700;font-size:13px;color:#e6e6e6}.barrow{display:flex;align-items:center;gap:10px}.barrow .bar{flex:1}.pctlbl{font-size:12px;font-weight:700;color:#e6e6e6;min-width:40px;text-align:right;display:none}.stageline{font-size:12px;color:#9aa0a6;font-style:italic;display:none;margin:0 0 8px}.warnline{color:#e0a458;font-size:12px;margin:4px 0}.note{color:#9aa0a6;font-size:12px;margin:8px 0;line-height:1.5}
.warnbox{background:#3a1c1c;border:1px solid #b3402e;color:#ffb4a3;border-radius:8px;padding:10px 12px;font-size:13px;line-height:1.5;margin:12px 0}
#e_treebox{max-height:320px;overflow:auto;background:#1b1d21;border-radius:8px;padding:8px;font-size:13px;margin:8px 0}
#e_roots{background:#1b1d21;border-radius:8px;padding:8px;font-size:13px;margin:8px 0}
</style></head><body>
<div class="topbar"><div class="tbinner">
 <a class="quitbtn" href="#" onclick="quitApp();return false" title="Close Rekordbox Migrator">&#10005; Quit</a>
 <div class="hcenter">
  <h1>Rekordbox Migrator</h1>
  <div class="ver" id="ver"></div>
  <div class="sub">Move your rekordbox DJ library between computers (Windows and Mac). One file, no setup.</div>
  <div class="cred">Open source &mdash; for DJs</div>
  <div class="cred">built by: Roger Martinez</div>
  <div class="cred"><a href="https://github.com/rogermmf" target="_blank" rel="noopener" style="color:#9aa0a6;text-decoration:none">github.com/rogermmf</a> &middot; <a href="https://github.com/rogermmf/rekordbox-migrator/issues/new/choose" target="_blank" rel="noopener" style="color:#9aa0a6;text-decoration:none">Report a bug</a></div>
 </div>
 <div class="powered">
  <div class="cred">Powered by:</div>
  <div class="hlogos">
   <a href="https://unicornus.ai" target="_blank" rel="noopener" title="Unicornus.ai"><img class="ic" src="/assets/unicornus.png" alt="Unicornus.ai"></a>
   <a href="https://finessedhub.com" target="_blank" rel="noopener" title="The Finessed Hub"><img src="/assets/finessed.png" alt="The Finessed Hub"></a>
  </div>
 </div>
 </div>
</div>
<div class="wrap">
<div class="tabs"><div class="tab active" id="tab-export" onclick="show('export')">Export &mdash; old computer</div><div class="tab" id="tab-import" onclick="show('import')">Import &mdash; new computer</div></div>

<div id="panel-export">
 <div class="intro">Run this on the computer you are LEAVING. <b>Close rekordbox first.</b> Scan finds your rekordbox core (database, playlists, cues, streaming links) and your music files; then everything is packed into one backup folder you carry to the other computer.</div>
 <div class="row" style="margin-top:4px"><button id="e_scan" class="scanbtn" onclick="scanCore()">Scan my system</button><span id="e_scanstatus" class="scanline">Not scanned yet &mdash; start here.</span></div><div id="e_warn"></div>
 <div class="chkhelp" style="margin-left:0">Scanning only <b>reads</b> your computer. It never changes, moves or deletes any file. Everything below stays locked until the scan finishes.</div>
 <div id="e_gate" class="gated">
  <div class="tsect">Rekordbox core (always backed up)</div>
  <div class="note">The core is your rekordbox database: playlists, cues, beatgrids, history, and the links to streamed songs (Beatport, TIDAL&hellip;). If your library lives on another drive (e.g. D:\PIONEER\Master), it is detected automatically.</div>
  <div id="e_roots">Run the scan first.</div>
  <div class="tsect">Your music files</div>
  <div class="note">Tick the folders you want to carry over. Only audio files are copied (mp3, wav, aiff, flac, m4a&hellip;). Use <b>Add folder&hellip;</b> for music stored anywhere else.</div>
  <div class="scanline" id="m_status">Music scan will start after the system scan.</div>
  <div id="e_treebox">&nbsp;</div>
  <div class="row" style="margin-top:2px"><button class="sec" onclick="addMusicFolder()">Add folder&hellip;</button></div>
  <div class="row"><label>Save backup to</label><input type="text" id="e_out"><button class="sec" onclick="browse('e_out')">Browse</button></div>
  <div class="help">A folder named <span class="ex">RekordboxBackup_&hellip;</span> is created here. Tip: an external drive with enough free space.</div>
  <div class="barrow"><div class="bar" id="e_bar"><i id="e_barfill"></i></div><span class="pctlbl" id="e_bar_pct"></span></div><div class="stageline" id="e_bar_stage"></div>
  <div class="row" style="margin-top:12px;align-items:center"><button onclick="doExport()">Create backup</button><span id="e_total" class="sizebadge" style="margin-left:14px"></span></div>
 </div>
</div>

<div id="panel-import" class="hide">
 <div class="intro">Run this on the computer you are MOVING TO. Install rekordbox, close it, then point this at the backup folder you made on the other computer. Always run <b>Preview</b> first &mdash; it shows exactly what will happen without changing anything.</div>
 <div class="row"><label>Backup folder</label><input type="text" id="i_pkg"><button class="sec" onclick="browse('i_pkg','backup')">Browse</button></div>
 <div class="help"><b>What it is:</b> the folder Export created on the other computer &mdash; it appears as <span class="ex">(backup) RekordboxBackup_&hellip;</span> in the picker.</div>
 <div class="row"><label>External library restore to</label><input type="text" id="i_ext"><button class="sec" onclick="browse('i_ext')">Browse</button></div>
 <div class="help">Only used if your library lived on another drive (e.g. <span class="ex">D:\PIONEER\Master</span>) and that drive does not exist on this computer. Leave blank to restore to the same place / a safe default.</div>
 <div class="warnbox">&#9888; Importing <b>OVERWRITES</b> existing rekordbox files and folders on this computer and it <b>can&rsquo;t be undone</b>. Music merges into pre-existing folders of the same name &mdash; nothing that already exists disappears unless a file with the same name is replaced by the backup&rsquo;s copy.</div>
 <div class="chk"><label style="cursor:pointer"><input type="checkbox" id="i_confirm" onchange="confirmToggle()"> I understand &mdash; overwrite and merge as described above</label></div>
 <div class="barrow"><div class="bar" id="i_bar"><i id="i_barfill"></i></div><span class="pctlbl" id="i_bar_pct"></span></div><div class="stageline" id="i_bar_stage"></div>
 <div class="row" style="margin-top:14px"><button class="sec" onclick="doImport(true)">Preview (dry run)</button><button id="i_go" disabled onclick="doImport(false)">Restore backup</button></div>
 <div class="chkhelp" style="margin-left:0;margin-top:8px">When it finishes: open rekordbox and follow the popup guidance.</div>
</div>

<pre id="log"></pre>
</div>
<div id="picker"><div id="pbox"><div class="row" style="padding:10px"><b id="pcur" style="flex:1;font-size:12px"></b><button class="sec" onclick="showDrives()">Drives</button><button class="sec" onclick="closePicker()">Cancel</button><button onclick="choose()">Use this folder</button></div><div id="plist"></div></div></div>
<script>
setInterval(function(){fetch("/api/ping").catch(function(){})},3000);
function showGuidePopup(list){var ov=document.createElement("div");ov.style.cssText="position:fixed;inset:0;background:rgba(0,0,0,.55);z-index:99;display:flex;align-items:center;justify-content:center";var bx=document.createElement("div");bx.style.cssText="background:#26282c;border:1px solid #3a3d42;border-radius:10px;max-width:480px;padding:22px 26px;color:#e6e6e6;font-size:14px;line-height:1.55";bx.innerHTML="<b>After the restore</b><br><br>"+list.map(function(c){return "&bull; "+c;}).join("<br><br>")+"<br><br>";var ok=document.createElement("button");ok.textContent="Got it";ok.onclick=function(){document.body.removeChild(ov);};bx.appendChild(ok);ov.appendChild(bx);document.body.appendChild(ov);}
function quitApp(){fetch("/api/quit").finally(function(){document.body.innerHTML='<div style="font-family:sans-serif;color:#9aa0a6;text-align:center;margin-top:120px">Rekordbox Migrator closed. You can close this tab.</div>';});}
var dflt={};
function show(t){document.getElementById("panel-export").className=t=="export"?"":"hide";document.getElementById("panel-import").className=t=="import"?"":"hide";document.getElementById("tab-export").className="tab"+(t=="export"?" active":"");document.getElementById("tab-import").className="tab"+(t=="import"?" active":"");}
function gv(id){return document.getElementById(id).value.trim();}
async function load(){var r=await fetch("/api/defaults");dflt=await r.json();document.getElementById("e_out").value=dflt.desktop||dflt.home||"";var ve=document.getElementById("ver");if(ve)ve.textContent="v"+(dflt.version||"");}
load();
var pTarget=null,pPath="",pMode="dir",pCb=null;
function browse(id,mode){pTarget=id;pCb=null;pMode=mode||"dir";openAt(gv(id)||dflt.home||"/");document.getElementById("picker").style.display="flex";}
function pickFolder(cb){pTarget=null;pCb=cb;pMode="dir";openAt(dflt.home||"/");document.getElementById("picker").style.display="flex";}
function closePicker(){document.getElementById("picker").style.display="none";pCb=null;}
function choose(){if(pCb){var f=pCb;pCb=null;document.getElementById("picker").style.display="none";f(pPath);return;}if(pTarget)document.getElementById(pTarget).value=pPath;closePicker();}
async function openAt(p){var r=await fetch("/api/ls?path="+encodeURIComponent(p));var j=await r.json();pPath=j.path;document.getElementById("pcur").textContent=j.path;var list=document.getElementById("plist");list.innerHTML="";var up=document.createElement("div");up.className="pitem";up.textContent=".. (up)";up.onclick=function(){openAt(j.parent);};list.appendChild(up);if(pMode=="backup"&&j.backups){j.backups.forEach(function(bn){var be=document.createElement("div");be.className="pitem";be.style.color="#d9a07a";be.textContent="(backup) "+bn;be.onclick=function(){if(pTarget)document.getElementById(pTarget).value=j.path.replace(/[\/\\]+$/,"")+(j.sep||"/")+bn;closePicker();};list.appendChild(be);});}
j.dirs.concat(pMode=="backup"?[]:(j.backups||[])).forEach(function(d){var el=document.createElement("div");el.className="pitem";el.textContent="[dir] "+d;el.onclick=function(){openAt(j.path.replace(/[\/\\]+$/,"")+(j.sep||"/")+d);};list.appendChild(el);});}
async function showDrives(){var r=await fetch("/api/drives");var j=await r.json();var list=document.getElementById("plist");list.innerHTML="";document.getElementById("pcur").textContent="Drives / locations";(j.drives||[]).forEach(function(d){var el=document.createElement("div");el.className="pitem";el.textContent="[drive] "+d;el.onclick=function(){openAt(d);};list.appendChild(el);});}
var CORE=0;
function fmtBytes(n){n=parseInt(n||0);if(!n)return "0 B";var u=["B","KB","MB","GB","TB"];var i=Math.floor(Math.log(n)/Math.log(1024));return (n/Math.pow(1024,i)).toFixed(i?1:0)+" "+u[i];}
function musicRow(f){var row=document.createElement("label");row.className="tfold";var cb=document.createElement("input");cb.type="checkbox";cb.checked=true;cb.setAttribute("data-path",f.path);cb.setAttribute("data-bytes",f.bytes||0);cb.setAttribute("data-files",f.files||0);cb.setAttribute("data-loose",f.loose?"1":"0");cb.onchange=recalcTotal;var nm=document.createElement("span");nm.className="nm";nm.textContent=f.path+(f.loose?" (loose files)":"");var sz=document.createElement("span");sz.className="sz";sz.textContent=fmtBytes(f.bytes)+" · "+f.files+" file"+(f.files==1?"":"s");row.appendChild(cb);row.appendChild(nm);row.appendChild(sz);return row;}
function recalcTotal(){var el=document.getElementById("e_total");if(!el)return;var add=0,k=0;document.querySelectorAll("#e_treebox input:checked").forEach(function(c){add+=parseInt(c.getAttribute("data-bytes")||"0");k++;});el.textContent="Backup size: "+fmtBytes(CORE+add)+" · core "+fmtBytes(CORE)+" + music "+fmtBytes(add)+" ("+k+" folder"+(k==1?"":"s")+")";}
async function scanCore(){var st=document.getElementById("e_scanstatus");var sb=document.getElementById("e_scan");st.textContent="Scanning… large libraries take a moment.";sb.disabled=true;try{var r=await fetch("/api/scan");var j=await r.json();CORE=0;var box=document.getElementById("e_roots");box.innerHTML="";(j.roots||[]).forEach(function(rt){var row=document.createElement("div");row.className="tfold";var nm=document.createElement("span");nm.className="nm";nm.innerHTML="<b>"+rt.label+"</b><br>"+rt.path+(rt.exists?"":" (not found)");var sz=document.createElement("span");sz.className="sz";sz.textContent=rt.exists?fmtBytes(rt.bytes):"";row.appendChild(nm);row.appendChild(sz);box.appendChild(row);if(rt.exists)CORE+=parseInt(rt.bytes||0);});st.textContent="Done — rekordbox "+(j.appVer||"?")+" · core ≈ "+fmtBytes(CORE)+".";var wv=document.getElementById("e_warn");wv.innerHTML="";(j.warnings||[]).forEach(function(wm){var dw=document.createElement("div");dw.className="warnline";dw.textContent="⚠ "+wm;wv.appendChild(dw);});if(j.pathIssues){var fx=document.createElement("div");fx.className="row";fx.innerHTML='<button class="sec" onclick="doFix(true)">Preview repair</button><button onclick="doFix(false)">Repair rekordbox settings</button>';wv.appendChild(fx);}document.getElementById("e_gate").classList.remove("gated");recalcTotal();await fetch("/api/musicscan/start",{method:"POST",headers:{"Content-Type":"application/json"},body:"{}"});pollMusic();}catch(e){st.textContent="Scan failed: "+e;}sb.disabled=false;}
var mTimer=null;
function pollMusic(){if(mTimer)clearInterval(mTimer);mTimer=setInterval(async function(){try{var r=await fetch("/api/musicscan/status");var j=await r.json();var st=document.getElementById("m_status");if(j.state=="running"){st.textContent="Scanning your music… "+(j.scannedDirs||0)+" folders checked · "+(j.foundFiles||0)+" audio files ("+fmtBytes(j.foundBytes)+") found"+(j.current?" — "+j.current:"");}else if(j.state=="done"){clearInterval(mTimer);mTimer=null;st.textContent="Music scan done — "+(j.foundFiles||0)+" audio files, "+fmtBytes(j.foundBytes)+". Untick anything you do not want.";var box=document.getElementById("e_treebox");box.innerHTML="";(j.folders||[]).forEach(function(f){box.appendChild(musicRow(f));});if(!(j.folders||[]).length)box.textContent="No music files found in the usual places — use Add folder…";recalcTotal();}}catch(e){}},500);}
function addMusicFolder(){pickFolder(async function(p){var r=await fetch("/api/musicscan/addfolder",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({path:p})});var j=await r.json();if(j.folder){var box=document.getElementById("e_treebox");box.appendChild(musicRow(j.folder));recalcTotal();}});}
async function streamBar(url,body,barId,fillId){var L=document.getElementById("log");L.textContent="Working…";var bar=document.getElementById(barId),fill=document.getElementById(fillId);bar.style.display="block";fill.style.width="0%";var pctEl=document.getElementById(barId+"_pct"),stEl=document.getElementById(barId+"_stage");if(pctEl){pctEl.style.display="inline";pctEl.textContent="0%";}if(stEl){stEl.style.display="none";stEl.textContent="";}var r=await fetch(url,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});var rd=r.body.getReader(),dec=new TextDecoder(),bufp="",log="";while(true){var x=await rd.read();if(x.done)break;bufp+=dec.decode(x.value,{stream:true});var lines=bufp.split("\n");bufp=lines.pop();lines.forEach(function(ln){var m=ln.match(/^@@P@@(\d+)$/);if(m){fill.style.width=m[1]+"%";if(pctEl)pctEl.textContent=m[1]+"%";}else{var st=ln.match(/^@@S@@(.*)$/);if(st){if(stEl){stEl.style.display="block";stEl.textContent=st[1];}}else{var pp=ln.match(/^@@POP@@(.*)$/);if(pp){try{showGuidePopup(JSON.parse(pp[1]));}catch(e){}}else{log+=ln+"\n";}}}});L.textContent=log;L.scrollTop=L.scrollHeight;}if(bufp)L.textContent=log+bufp;fill.style.width="100%";if(pctEl)pctEl.textContent="100%";if(stEl)stEl.style.display="none";}
function doExport(){var music=[];document.querySelectorAll("#e_treebox input:checked").forEach(function(c){music.push({path:c.getAttribute("data-path"),bytes:parseInt(c.getAttribute("data-bytes")||"0"),files:parseInt(c.getAttribute("data-files")||"0"),loose:c.getAttribute("data-loose")=="1"});});streamBar("/api/export",{outDir:gv("e_out"),music:music},"e_bar","e_barfill");}
function doFix(dry){if(!dry&&!confirm("Repair rekordbox settings now?\n\nThis app will ask rekordbox to quit. Save your work in rekordbox first, and answer any save question it shows.\n\nEach changed file keeps its original next to it (*.before-pathfix-*)."))return;streamBar("/api/fixpaths",{dryRun:!!dry,confirm:!dry},"e_bar","e_barfill");}
function confirmToggle(){document.getElementById("i_go").disabled=!document.getElementById("i_confirm").checked;}
function doImport(dry){if(!dry&&!document.getElementById("i_confirm").checked)return;streamBar("/api/import",{pkgDir:gv("i_pkg"),masterExtDest:gv("i_ext"),dryRun:!!dry,confirm:document.getElementById("i_confirm").checked},"i_bar","i_barfill");}
</script></body></html>`
