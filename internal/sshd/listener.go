package sshd

import (
	"net"
	"net/netip"
	"sync"

	"kodbox/internal/limits"
)

// limitListener släpper bara igenom ett visst antal nya anslutningar per
// IP-adress och minut, och ett visst antal samtidiga totalt. Resten stängs
// direkt, innan någon SSH-handskakning har kostat något.
type limitListener struct {
	net.Listener
	perIP *limits.Rate
	total *limits.Slots
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if !l.perIP.Allow(clientKey(conn.RemoteAddr())) || !l.total.Acquire("alla") {
			conn.Close()
			continue
		}
		return &countedConn{Conn: conn, release: func() { l.total.Release("alla") }}, nil
	}
}

// countedConn lämnar tillbaka sin plats när anslutningen stängs.
type countedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *countedConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

// clientKey är det som gränserna räknas per: IPv4-adressen, eller för
// IPv6 hela /64-nätet, eftersom en enda kund ofta har ett helt sådant.
func clientKey(addr net.Addr) string {
	ap, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return addr.String()
	}
	ip := ap.Addr().Unmap()
	if ip.Is6() {
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return ip.String()
}
