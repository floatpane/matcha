package daemon

import (
	"net"
	"time"
)

// clientWriteTimeout is how long a client may take to read what it is sent. It
// is a variable so tests can shorten it.
var clientWriteTimeout = 10 * time.Second

// clientListener accepts connections that are closed when the client stops
// reading, as a suspended app does. The syncs and the other clients would
// otherwise wait for it. An app that goes on later connects again.
type clientListener struct{ net.Listener }

func (l clientListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return clientConn{conn}, nil
}

type clientConn struct{ net.Conn }

func (c clientConn) Write(data []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(clientWriteTimeout)); err != nil {
		return 0, err
	}
	n, err := c.Conn.Write(data)
	if err != nil {
		_ = c.Close() // the client could not make sense of what follows half a message
	}
	return n, err
}
