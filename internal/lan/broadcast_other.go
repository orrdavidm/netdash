//go:build !unix

package lan

import (
	"context"
	"net"
)

// broadcastConn returns a UDP socket to send magic packets from. Windows
// sends to broadcast addresses without asking first.
func broadcastConn(ctx context.Context) (net.PacketConn, error) {
	var lc net.ListenConfig
	return lc.ListenPacket(ctx, "udp4", ":0")
}
