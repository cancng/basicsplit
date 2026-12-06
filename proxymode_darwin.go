package main

// runProxyMode: proxy mode exists to keep the WinDivert driver away from
// Windows anti-cheats; macOS always uses pf.
func runProxyMode(cfg *Config) {
	fatal("divert = false (proxy mode) is only supported on Windows")
}
