package p2p

import "github.com/pion/transport/v4"

func testBoundedNet(network transport.Net) transport.Net { return &diagnosticNet{network} }
