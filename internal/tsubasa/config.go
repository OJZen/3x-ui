// Package tsubasa manages an operator-installed Tsubasa core through systemd
// and its local control API. The panel does not link the core's Go module.
package tsubasa

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const (
	DefaultAddress = "10.153.0.1/24"
	MaxPeers       = 64
)

// Config is the supported Linux gateway configuration for the local inbound.
type Config struct {
	listen  string
	address netip.Prefix
}

func ParseConfig(inbound *model.Inbound) (Config, error) {
	if inbound.NodeID != nil {
		return Config{}, errors.New("Tsubasa inbounds must be hosted on this panel")
	}
	if inbound.Port < 1 || inbound.Port > 65535 {
		return Config{}, errors.New("Tsubasa requires a UDP port between 1 and 65535")
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "0.0.0.0"
	}
	ip, err := netip.ParseAddr(listen)
	if err != nil || ip.Zone() != "" {
		return Config{}, errors.New("Tsubasa listen address must be an IP address")
	}
	var settings struct {
		TunAddress string `json:"tunAddress"`
	}
	if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil {
		return Config{}, errors.New("invalid Tsubasa settings")
	}
	if settings.TunAddress == "" {
		settings.TunAddress = DefaultAddress
	}
	address, err := netip.ParsePrefix(settings.TunAddress)
	if err != nil || !address.Addr().Is4() || !address.Addr().IsPrivate() ||
		address.Bits() != 24 || address.Addr().As4()[3] != 1 {
		return Config{}, errors.New("Tsubasa tunnel address must be a private IPv4 gateway ending in .1/24")
	}
	return Config{listen: net.JoinHostPort(ip.String(), strconv.Itoa(inbound.Port)), address: address}, nil
}

func (c Config) peerIP(slot uint8) netip.Addr {
	bytes := c.address.Addr().As4()
	bytes[3] = slot
	return netip.AddrFrom4(bytes)
}

func (c Config) serverConfig(dir string) string {
	return fmt.Sprintf("mode = \"server\"\nlisten = %q\ntun-addr = %q\ngateway = true\nstreams = true\nfec = true\nobfs = true\npeers = %q\ncontrol = %q\n",
		c.listen, c.address.String(), dir+"/peers.toml", "unix:"+dir+"/control.sock")
}

// Link returns the documented yamabiko share URI for an attached client.
func (c Config) Link(peer model.TsubasaPeer, host string, port int, name string) string {
	query := url.Values{"ip": {netip.PrefixFrom(c.peerIP(peer.Slot), c.address.Bits()).String()}, "obfs": {"tls"}}
	link := url.URL{
		Scheme: "tsubasa", User: url.User(peer.Password), Host: net.JoinHostPort(host, strconv.Itoa(port)),
		RawQuery: query.Encode(), Fragment: name,
	}
	return link.String()
}
