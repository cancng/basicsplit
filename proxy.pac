// basicsplit: matching domains go through SOCKS5 (the tunnel), the rest direct.
function FindProxyForURL(url, host) {
	host = host.toLowerCase();
	if (isPlainHostName(host) || shExpMatch(host, "*.local")) return "DIRECT";
	if (host === "wowhead.com" || dnsDomainIs(host, ".wowhead.com")) return "SOCKS5 127.0.0.1:1080";
	if (host === "zamimg.com" || dnsDomainIs(host, ".zamimg.com")) return "SOCKS5 127.0.0.1:1080";
	if (host === "ifconfig.me" || dnsDomainIs(host, ".ifconfig.me")) return "SOCKS5 127.0.0.1:1080";
	return "DIRECT";
}
