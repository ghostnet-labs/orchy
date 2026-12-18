package hands

import (
	"encoding/binary"
	"net"
)

// serveDNS answers every lookup from the VM at once with "no such name". The
// VM has no DNS to ask, and without an answer each lookup, such as git's for
// its own host name, would hang until it timed out.
func serveDNS(c net.PacketConn) {
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		if a := noSuchName(buf[:n]); a != nil {
			c.WriteTo(a, from)
		}
	}
}

// noSuchName turns a query into its NXDOMAIN answer, or nil if it isn't one.
func noSuchName(q []byte) []byte {
	if len(q) < 12 || q[2]&0x80 != 0 || binary.BigEndian.Uint16(q[4:]) != 1 {
		return nil
	}
	end := 12
	for end < len(q) && q[end] != 0 { // the name's labels
		end += int(q[end]) + 1
	}
	if end += 5; end > len(q) { // its final zero, the type and the class
		return nil
	}
	a := append([]byte(nil), q[:end]...)
	a[2] = 0x80 | q[2]&0x79 // a response, keeping the opcode and recursion bits
	a[3] = 0x80 | 3         // recursion available; no such name
	clear(a[6:12])          // no answers, authorities or extras follow
	return a
}
