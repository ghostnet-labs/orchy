package vm

import (
	"net"
	"net/netip"

	"golang.zx2c4.com/wireguard/conn"
)

// loopback is a WireGuard socket on 127.0.0.1 only. WireGuard's own bind
// listens on every interface, and only Softnet, on this Mac, ever needs it.
type loopback struct{ c *net.UDPConn }

func (b *loopback) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	if b.c != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
	if err != nil {
		return nil, 0, err
	}
	c.SetReadBuffer(1 << 22)
	c.SetWriteBuffer(1 << 22)
	b.c = c
	recv := func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		n, from, err := c.ReadFromUDPAddrPort(packets[0])
		if err != nil {
			return 0, err
		}
		sizes[0], eps[0] = n, endpoint(from)
		return 1, nil
	}
	return []conn.ReceiveFunc{recv}, c.LocalAddr().(*net.UDPAddr).AddrPort().Port(), nil
}

func (b *loopback) Close() error {
	if b.c == nil {
		return nil
	}
	err := b.c.Close()
	b.c = nil
	return err
}

func (b *loopback) Send(bufs [][]byte, ep conn.Endpoint) error {
	to, ok := ep.(endpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	c := b.c
	if c == nil {
		return net.ErrClosed
	}
	for _, buf := range bufs {
		if _, err := c.WriteToUDPAddrPort(buf, netip.AddrPort(to)); err != nil {
			return err
		}
	}
	return nil
}

func (b *loopback) ParseEndpoint(s string) (conn.Endpoint, error) {
	a, err := netip.ParseAddrPort(s)
	return endpoint(a), err
}
func (b *loopback) SetMark(uint32) error { return nil }
func (b *loopback) BatchSize() int       { return 1 }

type endpoint netip.AddrPort

func (e endpoint) ClearSrc()           {}
func (e endpoint) SrcToString() string { return "" }
func (e endpoint) SrcIP() netip.Addr   { return netip.Addr{} }
func (e endpoint) DstToString() string { return netip.AddrPort(e).String() }
func (e endpoint) DstIP() netip.Addr   { return netip.AddrPort(e).Addr() }
func (e endpoint) DstToBytes() []byte  { b, _ := netip.AddrPort(e).MarshalBinary(); return b }
