package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	pacFileName  = "proxy.pac"
	windivertSvc = "WinDivert"
)

var (
	wininet       = windows.NewLazyDLL("wininet.dll")
	procSetOption = wininet.NewProc("InternetSetOptionW")
)

const (
	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
	internetOptionPerConnOption   = 75
)

const internetPerConnAutoconfigURL = 4

// See INTERNET_PER_CONN_OPTION_LISTW / INTERNET_PER_CONN_OPTIONW in wininet.h.
type perConnOption struct {
	Option uint32
	Value  uintptr // union: LPWSTR pszValue or DWORD dwValue
}

type perConnOptionList struct {
	Size        uint32
	Connection  *uint16 // nil = LAN (all connections)
	OptionCount uint32
	OptionError uint32
	Options     *perConnOption
}

// setAutoConfigURL configures the PAC through WinINET itself, like the
// control panel does. Writing the AutoConfigURL registry value directly is
// not enough: WinINET and the browsers read the cached configuration from
// HKCU\...\Internet Settings\Connections, which only this call updates.
func setAutoConfigURL(pacURL string) error {
	u16, err := windows.UTF16PtrFromString(pacURL)
	if err != nil {
		return err
	}
	opts := []perConnOption{{Option: internetPerConnAutoconfigURL, Value: uintptr(unsafe.Pointer(u16))}}
	list := perConnOptionList{
		Size:        uint32(unsafe.Sizeof(perConnOptionList{})),
		OptionCount: uint32(len(opts)),
		Options:     &opts[0],
	}
	r, _, err := procSetOption.Call(0, internetOptionPerConnOption,
		uintptr(unsafe.Pointer(&list)), uintptr(list.Size))
	if r == 0 {
		return err
	}
	return nil
}

// notifyProxyChange tells running browsers that the proxy settings changed.
// Writing AutoConfigURL to the registry alone is not enough: WinINET apps
// only re-read it when this broadcast is sent.
func notifyProxyChange() {
	procSetOption.Call(0, internetOptionSettingsChanged, 0, 0)
	procSetOption.Call(0, internetOptionRefresh, 0, 0)
}

// pacDomains collects the domains of every rule; proxy mode is domain based,
// the exe part of a rule doesn't matter there.
func (c *Config) pacDomains() []string {
	var out []string
	for _, r := range c.Rules {
		out = append(out, r.Domains...)
	}
	return out
}

func buildPAC(domains []string, listen string) string {
	var b strings.Builder
	b.WriteString("// basicsplit: matching domains go through SOCKS5 (the tunnel), the rest direct.\n")
	// No DIRECT fallback: browsers would skip the proxy for minutes after one
	// failure, and these sites are listed because direct doesn't work.
	b.WriteString("function FindProxyForURL(url, host) {\n")
	b.WriteString("\thost = host.toLowerCase();\n")
	b.WriteString("\tif (isPlainHostName(host) || shExpMatch(host, \"*.local\")) return \"DIRECT\";\n")
	for _, d := range domains {
		d = strings.Trim(strings.ToLower(d), ".")
		fmt.Fprintf(&b, "\tif (host === \"%s\" || dnsDomainIs(host, \".%s\")) "+
			"return \"SOCKS5 %s\";\n", d, d, listen)
	}
	b.WriteString("\treturn \"DIRECT\";\n}\n")
	return b.String()
}

func pacPath() string {
	exe, err := os.Executable()
	if err != nil {
		return pacFileName
	}
	return filepath.Join(filepath.Dir(exe), pacFileName)
}

// pacListenAddr is the loopback HTTP address the PAC is served on: the
// listen port + 1 (127.0.0.1:1080 -> 127.0.0.1:1081). Chrome no longer
// fetches PAC files from file:// URLs, so the script has to come from http.
func pacListenAddr(listen string) string {
	_, port, _ := net.SplitHostPort(listen)
	n, _ := strconv.Atoi(port)
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(n+1))
}

// servePAC serves the generated PAC script over HTTP so browsers (Chrome
// refuses file:// PAC URLs) can download it. The listener is created
// synchronously so registration happens only once it is up.
func servePAC(listen, addr string) (func() error, error) {
	writePACFile(listen)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/proxy.pac", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(buildPAC(current.Load().pacDomains(), listen)))
	})
	return func() error { return http.Serve(ln, mux) }, nil
}

// writePACFile keeps a copy of the script on disk, only for inspection.
func writePACFile(listen string) {
	script := buildPAC(current.Load().pacDomains(), listen)
	if err := os.WriteFile(pacPath(), []byte(script), 0o644); err != nil {
		log.Printf("could not write proxy.pac: %v", err)
	}
}

// registerPAC installs the PAC under a URL that is new every time, so that
// browsers fetch the script again and forget proxies they marked as failed.
func registerPAC(addr string) {
	u := fmt.Sprintf("http://%s/proxy.pac?v=%d", addr, time.Now().Unix())
	if _, err := installPAC(u); err != nil {
		log.Printf("could not install the PAC: %v", err)
	} else {
		log.Printf("PAC installed: %s", u)
	}
}

// installPAC registers the PAC URL with the current user's system proxy
// settings. Browsers pick this up immediately; other software keeps working
// as before.
func installPAC(pacURL string) (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.SET_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	if cur, _, err := k.GetStringValue("AutoConfigURL"); err == nil && !strings.HasPrefix(cur, "http://127.0.0.1:") {
		log.Printf("WARNING: replacing another PAC: %s", cur)
	}
	if err := k.SetStringValue("AutoConfigURL", pacURL); err != nil {
		return "", err
	}
	if err := setAutoConfigURL(pacURL); err != nil {
		log.Printf("could not write the WinINET PAC setting: %v", err)
	}
	notifyProxyChange()
	return pacURL, nil
}

// removePAC deletes the AutoConfigURL entry, but only if it still points to
// our own PAC server.
func removePAC() {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if cur, _, err := k.GetStringValue("AutoConfigURL"); err == nil && !strings.HasPrefix(cur, "http://127.0.0.1:") {
		return // someone else's PAC, leave it alone
	}
	k.DeleteValue("AutoConfigURL")
}

// cleanupWinDivert removes the WinDivert driver service left behind by an
// earlier run (e.g. after a crash or forced shutdown). Some game anti-cheats
// (CoD's Ricochet) refuse to start while that driver is loaded.
func cleanupWinDivert() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(windivertSvc)
	if err != nil {
		return // not installed, nothing to do
	}
	defer s.Close()
	log.Print("removing a leftover WinDivert driver service")
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		s.Control(svc.Stop)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if st, err := s.Query(); err != nil || st.State == svc.Stopped {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	s.Delete()
}

// runProxyMode routes traffic with a PAC file and the SOCKS5 listener instead
// of WinDivert, so no driver is loaded at all. It does not return.
func runProxyMode(cfg *Config) {
	if cfg.Listen == "" {
		fatal("divert = false needs listen to be set (e.g. listen = \"127.0.0.1:1080\")")
	}
	cleanupWinDivert()
	for _, r := range cfg.Rules {
		if len(r.Domains) == 0 {
			log.Printf("WARNING: rule '%s' has no domains; proxy mode is domain based, so it is ignored", r.Exe)
		}
	}
	pacAddr := pacListenAddr(cfg.Listen)
	serve, err := servePAC(cfg.Listen, pacAddr)
	if err != nil {
		fatal("Could not start the PAC server (%s): %v", pacAddr, err)
	}
	cleanup = removePAC
	go func() { fatal("PAC server: %v", serve()) }()
	registerPAC(pacAddr)
	go watchConfig(func() {
		writePACFile(cfg.Listen)
		registerPAC(pacAddr)
	})
	log.Print("proxy mode active (WinDivert not loaded)")
	select {} // the SOCKS5 goroutine fatals on error
}
