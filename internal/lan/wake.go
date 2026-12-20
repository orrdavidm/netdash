package lan

import (
	"bytes"
	"context"
	"fmt"
	"net"
)

// DefaultWakeAddr is where Wake sends magic packets unless told otherwise:
// the broadcast address of whatever network the machine is on, on the port
// Wake-on-LAN usually listens to.
const DefaultWakeAddr = "255.255.255.255:9"

// MagicPacket returns the Wake-on-LAN packet that wakes the machine with a
// MAC address: six bytes of 0xff, then the address 16 times.
func MagicPacket(mac string) ([]byte, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("%q isn't a MAC address", mac)
	}
	p := bytes.Repeat([]byte{0xff}, 6)
	for range 16 {
		p = append(p, hw...)
	}
	return p, nil
}

// A Waker sends magic packets to wake machines on the local network. Its
// zero value sends them to DefaultWakeAddr.
type Waker struct {
	// Addr is the broadcast address and port to send to, such as
	// 192.168.1.255:9.
	Addr string
}

// Wake sends a magic packet for the machine with a MAC address. Sending
// it says nothing about whether the machine woke up: one whose network card
// isn't set up for Wake-on-LAN ignores it. It only reaches the local network
// if Bield shares the machine's network, such as in Docker with
// network_mode: host.
func (w Waker) Wake(ctx context.Context, mac string) error {
	p, err := MagicPacket(mac)
	if err != nil {
		return err
	}
	addr := w.Addr
	if addr == "" {
		addr = DefaultWakeAddr
	}
	raddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return fmt.Errorf("wake-on-LAN address %q: %w", addr, err)
	}
	conn, err := broadcastConn(ctx)
	if err != nil {
		return fmt.Errorf("send a wake-on-LAN packet: %w", err)
	}
	defer conn.Close()
	// Machines asleep sometimes miss one, so send a few.
	for range 3 {
		if _, err := conn.WriteTo(p, raddr); err != nil {
			return fmt.Errorf("send a wake-on-LAN packet: %w", err)
		}
	}
	return nil
}
