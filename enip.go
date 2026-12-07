package main

import (
	"encoding/binary"
	"io"
	"net"
	"sync/atomic"
	"time"
)

var le = binary.LittleEndian
var sessionSequence atomic.Uint32

const (
	registerSession   = 0x65
	unregisterSession = 0x66
	sendRRData        = 0x6f
	sendUnitData      = 0x70
	idleTimeout       = 60 * time.Second
)

func (panel *terminal) serve(conn net.Conn) {
	defer conn.Close()
	state := session{panel: panel, transfers: make(map[uint16]transfer)}
	defer state.closeProvisioningPairs()
	var handle uint32
	header := make([]byte, 24)
	for {
		if conn.SetDeadline(time.Now().Add(idleTimeout)) != nil {
			return
		}
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		payload := make([]byte, le.Uint16(header[2:]))
		if _, err := io.ReadFull(conn, payload); err != nil {
			return
		}

		var status uint32
		var reply []byte
		switch le.Uint16(header) {
		case registerSession:
			switch {
			case len(payload) != 4 || handle != 0:
				status = 0x03
			case le.Uint16(payload) != 1:
				status = 0x69
			default:
				handle = sessionSequence.Add(1)
				reply = payload
			}
		case unregisterSession:
			return
		case listIdentity:
			local := conn.LocalAddr().(*net.TCPAddr)
			reply = listIdentityReply(local.IP, local.Port)
		case listServices:
			reply = listServicesReply()
		case sendRRData:
			if handle == 0 || le.Uint32(header[4:]) != handle {
				status = 0x64
				break
			}
			request, ok := unwrapRRData(payload)
			if !ok {
				status = 0x03
				break
			}
			reply = wrapRRData(state.cip(request))
		case sendUnitData:
			if handle == 0 || le.Uint32(header[4:]) != handle {
				status = 0x64
				break
			}
			var ok bool
			reply, ok = state.connectedData(payload)
			if !ok {
				status = 0x03
			} else if reply == nil {
				continue
			}
		default:
			status = 0x01
		}

		le.PutUint16(header[2:], uint16(len(reply)))
		le.PutUint32(header[4:], handle)
		le.PutUint32(header[8:], status)
		// Preserve the sender context at bytes 12–19.
		clear(header[20:])
		if _, err := conn.Write(append(header, reply...)); err != nil {
			return
		}
		if heartbeat := state.takeProvisioningHeartbeat(handle); heartbeat != nil {
			if _, err := conn.Write(heartbeat); err != nil {
				return
			}
		}
	}
}

// Direct unconnected messages carry a null address item and an unconnected data item.
func unwrapRRData(payload []byte) ([]byte, bool) {
	if len(payload) < 16 || le.Uint32(payload) != 0 || le.Uint16(payload[6:]) != 2 ||
		le.Uint32(payload[8:]) != 0 || le.Uint16(payload[12:]) != 0xb2 ||
		int(le.Uint16(payload[14:])) != len(payload)-16 {
		return nil, false
	}
	return payload[16:], true
}

func wrapRRData(message []byte) []byte {
	payload := make([]byte, 16, 16+len(message))
	le.PutUint16(payload[6:], 2)
	le.PutUint16(payload[12:], 0xb2)
	le.PutUint16(payload[14:], uint16(len(message)))
	return append(payload, message...)
}
