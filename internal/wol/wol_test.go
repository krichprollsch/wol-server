package wol

import (
	"net"
	"testing"
)

// ---------------------------------------------------------------------------
// MAC parsing tests
// ---------------------------------------------------------------------------

func TestWol_ParseMAC_ValidColonFormat(t *testing.T) {
	hw, err := parseMAC("AA:BB:CC:DD:EE:FF")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
	expected := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	for i, b := range hw {
		if b != expected[i] {
			t.Errorf("byte %d: expected %02x, got %02x", i, expected[i], b)
		}
	}
}

func TestWol_ParseMAC_ValidDashFormat(t *testing.T) {
	hw, err := parseMAC("AA-BB-CC-DD-EE-FF")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
	expected := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	for i, b := range hw {
		if b != expected[i] {
			t.Errorf("byte %d: expected %02x, got %02x", i, expected[i], b)
		}
	}
}

func TestWol_ParseMAC_ValidLowercase(t *testing.T) {
	hw, err := parseMAC("aa:bb:cc:dd:ee:ff")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
}

func TestWol_ParseMAC_TooShort(t *testing.T) {
	_, err := parseMAC("AA:BB:CC:DD:EE")
	if err == nil {
		t.Fatal("expected error for too-short MAC")
	}
}

func TestWol_ParseMAC_TooLong(t *testing.T) {
	_, err := parseMAC("AA:BB:CC:DD:EE:FF:11")
	if err == nil {
		t.Fatal("expected error for too-long MAC")
	}
}

func TestWol_ParseMAC_InvalidHex(t *testing.T) {
	_, err := parseMAC("XX:YY:ZZ:AA:BB:CC")
	if err == nil {
		t.Fatal("expected error for invalid hex characters")
	}
}

func TestWol_ParseMAC_Empty(t *testing.T) {
	_, err := parseMAC("")
	if err == nil {
		t.Fatal("expected error for empty MAC")
	}
}

func TestWol_ParseMAC_MixedSeparators(t *testing.T) {
	_, err := parseMAC("AA-BB:CC-DD:EE-FF")
	if err != nil {
		t.Fatalf("expected success with mixed separators, got %v", err)
	}
}

func TestWol_ParseMAC_SingleDigitOctets(t *testing.T) {
	hw, err := parseMAC("01:02:03:04:05:06")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
	if hw[0] != 0x01 || hw[5] != 0x06 {
		t.Error("unexpected byte values")
	}
}

func TestWol_ParseMAC_AllZeros(t *testing.T) {
	hw, err := parseMAC("00:00:00:00:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
	for i, b := range hw {
		if b != 0x00 {
			t.Errorf("byte %d: expected 00, got %02x", i, b)
		}
	}
}

func TestWol_ParseMAC_AllFFs(t *testing.T) {
	hw, err := parseMAC("FF:FF:FF:FF:FF:FF")
	if err != nil {
		t.Fatal(err)
	}
	if len(hw) != 6 {
		t.Fatalf("expected 6 bytes, got %d", len(hw))
	}
	for i, b := range hw {
		if b != 0xFF {
			t.Errorf("byte %d: expected FF, got %02x", i, b)
		}
	}
}

func TestWol_ParseMAC_ExtraSpaces(t *testing.T) {
	_, err := parseMAC(" AA:BB:CC:DD:EE:FF")
	if err == nil {
		t.Fatal("expected error for MAC with leading space")
	}
}

func TestWol_ParseMAC_ZeroWidthOctet(t *testing.T) {
	_, err := parseMAC("AA:BB:CC:DD::FF")
	if err == nil {
		t.Fatal("expected error for zero-width octet")
	}
}

// ---------------------------------------------------------------------------
// Magic packet construction tests
// ---------------------------------------------------------------------------

func TestWol_BuildMagicPacketLength(t *testing.T) {
	hw := net.HardwareAddr{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	packet := buildMagicPacket(hw)

	if len(packet) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(packet))
	}
}

func TestWol_BuildMagicPacket_LeadingFFBytes(t *testing.T) {
	hw := net.HardwareAddr{0x11, 0x22, 0x33, 0x44, 0x55, 0x66}
	packet := buildMagicPacket(hw)

	// First 6 bytes must be 0xFF.
	for i := 0; i < 6; i++ {
		if packet[i] != 0xFF {
			t.Errorf("byte %d: expected FF, got %02x", i, packet[i])
		}
	}
}

func TestWol_BuildMagicPacket_16Repetitions(t *testing.T) {
	hw := net.HardwareAddr{0xDE, 0xAD, 0xBE, 0xEF, 0xCA, 0xFE}
	packet := buildMagicPacket(hw)

	// After the 6 FF bytes, each group of 6 bytes should repeat the MAC.
	for i := 0; i < 16; i++ {
		offset := 6 + i*6
		for j := 0; j < 6; j++ {
			if packet[offset+j] != hw[j] {
				t.Errorf("repetition %d, byte %d: expected %02x, got %02x",
					i, j, hw[j], packet[offset+j])
			}
		}
	}
}

func TestWol_BuildMagicPacket_AllZerosMAC(t *testing.T) {
	hw := net.HardwareAddr{0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	packet := buildMagicPacket(hw)

	if len(packet) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(packet))
	}

	// First 6 bytes: FF.
	for i := 0; i < 6; i++ {
		if packet[i] != 0xFF {
			t.Errorf("byte %d: expected FF, got %02x", i, packet[i])
		}
	}

	// Rest: 16 copies of 00.
	for i := 6; i < 102; i++ {
		if packet[i] != 0x00 {
			t.Errorf("byte %d: expected 00, got %02x", i, packet[i])
		}
	}
}

func TestWol_BuildMagicPacket_AllFFsMAC(t *testing.T) {
	hw := net.HardwareAddr{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	packet := buildMagicPacket(hw)

	if len(packet) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(packet))
	}

	// Every byte should be 0xFF.
	for i, b := range packet {
		if b != 0xFF {
			t.Errorf("byte %d: expected FF, got %02x", i, b)
		}
	}
}

// ---------------------------------------------------------------------------
// Mock WolSender verification
// ---------------------------------------------------------------------------

type mockWolSender struct {
	macs []string
	err  error
}

func (m *mockWolSender) Send(mac string) error {
	m.macs = append(m.macs, mac)
	return m.err
}

func TestWol_MockSenderRecordsCall(t *testing.T) {
	mock := &mockWolSender{}

	err := mock.Send("AA:BB:CC:DD:EE:FF")
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.macs) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.macs))
	}
	if mock.macs[0] != "AA:BB:CC:DD:EE:FF" {
		t.Errorf("expected AA:BB:CC:DD:EE:FF, got %q", mock.macs[0])
	}
}

func TestWol_MockSenderMultipleCalls(t *testing.T) {
	mock := &mockWolSender{}

	mock.Send("AA:BB:CC:DD:EE:01")
	mock.Send("AA:BB:CC:DD:EE:02")

	if len(mock.macs) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.macs))
	}
}

func TestWol_MockSenderError(t *testing.T) {
	mock := &mockWolSender{err: net.InvalidAddrError("mock error")}

	err := mock.Send("AA:BB:CC:DD:EE:FF")
	if err == nil {
		t.Fatal("expected error from mock")
	}
}

// ---------------------------------------------------------------------------
// WolSender interface conformance
// ---------------------------------------------------------------------------

func TestWol_RealWolSenderImplementsInterface(t *testing.T) {
	var _ WolSender = (*RealWolSender)(nil)
}

func TestWol_MockSenderImplementsInterface(t *testing.T) {
	var _ WolSender = (*mockWolSender)(nil)
}
