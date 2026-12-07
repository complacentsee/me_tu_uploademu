package main

import (
	"bytes"
	"sync/atomic"
)

var provisioningSequence atomic.Uint32

type provisioningConnection struct {
	requestID uint32
	replyID   uint32
}

// View Designer opens a Class 3 connection to the observed PanelView
// provisioning object. This is scoped to the emulator's one terminal.
func (s *session) openProvisioning(data []byte) (byte, []byte) {
	const pathOffset = 36
	if len(data) < pathOffset || int(data[35])*2 != len(data)-pathOffset {
		return cipShortRequest, nil
	}
	target := []byte{0x21, 0, 0x09, 0x04, 0x24, 1, 0x80, 2, 0, 0, 0, 0}
	path := data[pathOffset:]
	if data[34]&0x0f != 3 || !bytes.HasSuffix(path, target) {
		return cipPathUnknown, nil
	}
	route := path[:len(path)-len(target)]
	hops, ok := parseRoute(route)
	if (!ok && len(route) != 0) || !s.provisioningRoute(hops) {
		return cipPathUnknown, nil
	}

	replyID := le.Uint32(data[6:10])
	if replyID == 0 || s.provisioning != nil {
		return cipUnsupported, nil
	}
	connection := &provisioningConnection{requestID: provisioningSequence.Add(1), replyID: replyID}
	s.provisioning = connection

	reply := le.AppendUint32(nil, connection.requestID)
	reply = le.AppendUint32(reply, connection.replyID)
	reply = append(reply, data[10:18]...) // Connection serial, originator vendor and originator serial.
	reply = append(reply, data[22:26]...) // O-to-T packet interval.
	reply = append(reply, data[30:34]...) // T-to-O packet interval.
	tracef("opened PanelView provisioning connection for %v", hops)
	return cipOK, append(reply, 0, 0) // Empty application reply and reserved byte.
}

func (s *session) provisioningRoute(hops []hop) bool {
	if !bridgeMode {
		return len(hops) == 0
	}
	return len(hops) == 2 && hops[0].port == portBackplane && hops[0].link == moduleSlot &&
		hops[1].port == portEthernet && hops[1].link == behindAddress
}

func (s *session) connectedData(payload []byte) ([]byte, bool) {
	if s.provisioning == nil || len(payload) < 22 || le.Uint32(payload) != 0 ||
		le.Uint16(payload[6:]) != 2 || le.Uint16(payload[8:]) != 0xa1 || le.Uint16(payload[10:]) != 4 ||
		le.Uint32(payload[12:]) != s.provisioning.requestID || le.Uint16(payload[16:]) != 0xb1 ||
		int(le.Uint16(payload[18:])) != len(payload)-20 {
		return nil, false
	}
	request := payload[22:]
	tracef("PanelView provisioning connected request: %d bytes", len(request))
	response := s.terminalMessage(request)
	reply := append([]byte(nil), payload[:22]...)
	le.PutUint32(reply[12:], s.provisioning.replyID)
	le.PutUint16(reply[18:], uint16(len(response)+2))
	return append(reply, response...), true
}
