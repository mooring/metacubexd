package server

import (
	"encoding/binary"
	"testing"
)

// networkDWORD encodes a port the way dwLocalPort stores it:
// network byte order in the low two bytes of the DWORD.
func networkDWORD(port int) uint32 {
	return uint32(port>>8) | uint32(port&0xff)<<8
}

func TestParseTCP4OwnerTable(t *testing.T) {
	buf := make([]byte, 4+2*24)
	binary.LittleEndian.PutUint32(buf, 2)
	// Row 0: established (state 5) on 9090, pid 111 — must be skipped.
	row := buf[4:]
	binary.LittleEndian.PutUint32(row[0:], 5)
	binary.LittleEndian.PutUint32(row[8:], networkDWORD(9090))
	binary.LittleEndian.PutUint32(row[20:], 111)
	// Row 1: listener on 9090, pid 4242.
	row = buf[4+24:]
	binary.LittleEndian.PutUint32(row[0:], mibTCPStateListen)
	binary.LittleEndian.PutUint32(row[8:], networkDWORD(9090))
	binary.LittleEndian.PutUint32(row[20:], 4242)

	if pid := parseTCP4OwnerTable(buf, 9090); pid != 4242 {
		t.Errorf("parseTCP4OwnerTable(9090) = %d, want 4242", pid)
	}
	if pid := parseTCP4OwnerTable(buf, 7897); pid != 0 {
		t.Errorf("parseTCP4OwnerTable(7897) = %d, want 0", pid)
	}
	if pid := parseTCP4OwnerTable(nil, 9090); pid != 0 {
		t.Errorf("parseTCP4OwnerTable(nil) = %d, want 0", pid)
	}
	if pid := parseTCP4OwnerTable(buf[:10], 9090); pid != 0 {
		t.Errorf("parseTCP4OwnerTable(truncated) = %d, want 0", pid)
	}
}

func TestParseTCP6OwnerTable(t *testing.T) {
	buf := make([]byte, 4+56)
	binary.LittleEndian.PutUint32(buf, 1)
	row := buf[4:]
	binary.LittleEndian.PutUint32(row[20:], networkDWORD(9090)) // dwLocalPort
	binary.LittleEndian.PutUint32(row[48:], mibTCPStateListen)  // dwState
	binary.LittleEndian.PutUint32(row[52:], 777)                // dwOwningPid

	if pid := parseTCP6OwnerTable(buf, 9090); pid != 777 {
		t.Errorf("parseTCP6OwnerTable(9090) = %d, want 777", pid)
	}
	if pid := parseTCP6OwnerTable(buf, 53); pid != 0 {
		t.Errorf("parseTCP6OwnerTable(53) = %d, want 0", pid)
	}
	// Non-listener state must not match.
	binary.LittleEndian.PutUint32(row[48:], 5)
	if pid := parseTCP6OwnerTable(buf, 9090); pid != 0 {
		t.Errorf("parseTCP6OwnerTable(established) = %d, want 0", pid)
	}
}

func TestPortFromNetworkDWORD(t *testing.T) {
	for _, port := range []int{53, 8081, 9090, 65535} {
		if got := portFromNetworkDWORD(networkDWORD(port)); got != port {
			t.Errorf("portFromNetworkDWORD(networkDWORD(%d)) = %d", port, got)
		}
	}
}
