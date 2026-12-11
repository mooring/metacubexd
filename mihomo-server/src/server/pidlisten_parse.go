package server

import "encoding/binary"

// Parsers for the Windows IP Helper owner-PID TCP listener tables
// (MIB_TCPTABLE_OWNER_PID / MIB_TCP6TABLE_OWNER_PID, tcpmib.h).
// Kept platform-independent so the row layouts are unit-tested on
// every OS; pidlisten_windows.go only fetches the raw tables.

const mibTCPStateListen = 2 // MIB_TCP_STATE_LISTEN

// portFromNetworkDWORD converts a dwLocalPort value (port in
// network byte order, stored in the low two bytes of the DWORD)
// to a host port number.
func portFromNetworkDWORD(v uint32) int {
	return int((v&0xff)<<8 | (v>>8)&0xff)
}

// parseTCP4OwnerTable returns the owning pid of the listener on
// port, or 0. Row layout (24 bytes, all DWORDs): dwState,
// dwLocalAddr, dwLocalPort, dwRemoteAddr, dwRemotePort,
// dwOwningPid.
func parseTCP4OwnerTable(buf []byte, port int) int {
	const rowSize = 24
	if len(buf) < 4 {
		return 0
	}
	n := int(binary.LittleEndian.Uint32(buf))
	for i := 0; i < n; i++ {
		off := 4 + i*rowSize
		if off+rowSize > len(buf) {
			return 0
		}
		row := buf[off : off+rowSize]
		if binary.LittleEndian.Uint32(row[0:]) != mibTCPStateListen {
			continue
		}
		if portFromNetworkDWORD(binary.LittleEndian.Uint32(row[8:])) != port {
			continue
		}
		return int(binary.LittleEndian.Uint32(row[20:]))
	}
	return 0
}

// parseTCP6OwnerTable returns the owning pid of the listener on
// port, or 0. Row layout (56 bytes): ucLocalAddr[16],
// dwLocalScopeId, dwLocalPort, ucRemoteAddr[16],
// dwRemoteScopeId, dwRemotePort, dwState, dwOwningPid. Note
// dwState sits near the end here, unlike the IPv4 row.
func parseTCP6OwnerTable(buf []byte, port int) int {
	const rowSize = 56
	if len(buf) < 4 {
		return 0
	}
	n := int(binary.LittleEndian.Uint32(buf))
	for i := 0; i < n; i++ {
		off := 4 + i*rowSize
		if off+rowSize > len(buf) {
			return 0
		}
		row := buf[off : off+rowSize]
		if binary.LittleEndian.Uint32(row[48:]) != mibTCPStateListen {
			continue
		}
		if portFromNetworkDWORD(binary.LittleEndian.Uint32(row[20:])) != port {
			continue
		}
		return int(binary.LittleEndian.Uint32(row[52:]))
	}
	return 0
}
