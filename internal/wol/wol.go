// Package wol provides Wake-on-LAN magic packet generation and sending.
package wol

import (
	"fmt"
	"net"
	"strings"
)

// ---------------------------------------------------------------------------
// WolSender interface (mockable for tests)
// ---------------------------------------------------------------------------

// WolSender sends a Wake-on-LAN magic packet to the given MAC address.
type WolSender interface {
	Send(mac string) error
}

// ---------------------------------------------------------------------------
// RealWolSender — UDP broadcast implementation
// ---------------------------------------------------------------------------

// RealWolSender sends WOL magic packets over UDP broadcast.
type RealWolSender struct {
	broadcast string
	port      int
}

// NewWolSender creates a RealWolSender that broadcasts to the given address
// and port.
func NewWolSender(broadcast string, port int) *RealWolSender {
	return &RealWolSender{broadcast: broadcast, port: port}
}

// Send constructs and sends a WOL magic packet for the given MAC address.
// Supported formats: AA:BB:CC:DD:EE:FF or AA-BB-CC-DD-EE-FF.
func (s *RealWolSender) Send(mac string) error {
	hw, err := parseMAC(mac)
	if err != nil {
		return fmt.Errorf("wol send: %w", err)
	}

	packet := buildMagicPacket(hw)

	addr := net.JoinHostPort(s.broadcast, fmt.Sprintf("%d", s.port))
	conn, err := net.Dial("udp4", addr)
	if err != nil {
		return fmt.Errorf("wol send: dial udp: %w", err)
	}
	defer conn.Close()

	n, err := conn.Write(packet)
	if err != nil {
		return fmt.Errorf("wol send: write: %w", err)
	}
	if n != len(packet) {
		return fmt.Errorf("wol send: short write: %d/%d bytes", n, len(packet))
	}

	return nil
}

// ---------------------------------------------------------------------------
// MAC parsing & magic packet construction
// ---------------------------------------------------------------------------

// parseMAC parses a MAC address in AA:BB:CC:DD:EE:FF or AA-BB-CC-DD-EE-FF
// format and returns the 6-byte hardware address.
func parseMAC(mac string) (net.HardwareAddr, error) {
	normalised := strings.ReplaceAll(mac, "-", ":")
	hw, err := net.ParseMAC(normalised)
	if err != nil {
		return nil, fmt.Errorf("invalid MAC %q: %w", mac, err)
	}
	if len(hw) != 6 {
		return nil, fmt.Errorf("invalid MAC %q: expected 6 bytes, got %d", mac, len(hw))
	}
	return hw, nil
}

// buildMagicPacket constructs a standard WOL magic packet:
// 6 bytes of 0xFF followed by 16 copies of the target MAC address.
func buildMagicPacket(hw net.HardwareAddr) []byte {
	packet := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		packet = append(packet, 0xFF)
	}
	for i := 0; i < 16; i++ {
		packet = append(packet, hw...)
	}
	return packet
}
