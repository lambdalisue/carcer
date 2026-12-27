package tart

import "strings"

// The guest asks a public resolver: the host's would answer with names of the
// networks the host is on.
var resolvers = []string{"1.1.1.1", "1.0.0.1"}

// Networks that are not the public internet (IANA's special-purpose registry),
// and @host, Softnet's name for the Mac itself.
var closed = []string{
	"@host",
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
}

// networkRules returns Softnet's allow and block lists: web and DNS to the
// public internet, and nothing else.
//
// Softnet ranks a rule with a port above one without, then the longer prefix.
// The closed networks are therefore blocked with a port range: a plain block
// would lose to "port 443" and leave the local network's web servers open.
func networkRules(alsoClosed []string) (allow, block string) {
	allows := []string{"out proto tcp port 443", "out proto tcp port 80"}
	for _, r := range resolvers {
		allows = append(allows, "out proto udp "+r+"/32 port 53", "out proto tcp "+r+"/32 port 53")
	}
	blocks := []string{"0.0.0.0/0"}
	for _, network := range append(append([]string{}, closed...), alsoClosed...) {
		blocks = append(blocks,
			"out proto tcp "+network+" port 1:65535",
			"out proto udp "+network+" port 1:65535")
	}
	return strings.Join(allows, ","), strings.Join(blocks, ",")
}
