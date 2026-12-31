package p2p

import (
	"net"
	"time"

	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/stdnet"
)

// boundedNet 讓每個 socket 都限制等待送出的時間，見 boundedSender。
type boundedNet struct{ transport.Net }

type boundedUDP struct {
	transport.UDPConn
	send boundedSender
}

func newBoundedNet() (transport.Net, error) {
	network, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &boundedNet{network}, nil
}

func (n *boundedNet) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return &boundedUDP{UDPConn: conn}, nil
}

func (c *boundedUDP) SetWriteDeadline(t time.Time) error { return c.send.setDeadline(c.UDPConn, t) }

func (c *boundedUDP) WriteTo(b []byte, to net.Addr) (int, error) {
	return c.send.writeTo(c.UDPConn, b, to)
}
