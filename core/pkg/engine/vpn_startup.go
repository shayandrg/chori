package engine

import (
	"fmt"
	"io"
	"net"
	"time"
)

// Check only the local mixed listener. External sites may be unavailable
// by design under the user's routing rules.
func checkVPNStartup(port int) error {
	deadline := time.Now().Add(2 * time.Second)
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), time.Until(deadline))
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	return checkSOCKSGreeting(conn)
}

func checkSOCKSGreeting(conn io.ReadWriter) error {
	// SOCKS5, one authentication method, no authentication.
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply != [2]byte{5, 0} {
		return fmt.Errorf("unexpected SOCKS5 greeting %x", reply)
	}
	return nil
}
