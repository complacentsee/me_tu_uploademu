package main

import (
	"bytes"
	"strconv"
	"sync/atomic"
)

var provisioningSequence atomic.Uint32

// View Designer opens a Class 3 connection to the observed PanelView
// provisioning object. This is scoped to the emulator's one terminal.
func (s *session) openProvisioning(data []byte) (byte, []byte) {
	const pathOffset = 40
	if len(data) < pathOffset || int(data[39])*2 != len(data)-pathOffset {
		return cipShortRequest, nil
	}
	target := []byte{0x21, 0, 0x09, 0x04, 0x24, 1, 0x80, 2}
	path := data[pathOffset:]
	if len(path) < len(target)+4 || data[38]&0x0f != 3 ||
		!bytes.HasSuffix(path[:len(path)-4], target) {
		return cipPathUnknown, nil
	}
	route := path[:len(path)-len(target)-4]
	hops, ok := parseRoute(route)
	if (!ok && len(route) != 0) || !s.provisioningRoute(hops) {
		return cipPathUnknown, nil
	}

	replyID := le.Uint32(data[6:10])
	if replyID == 0 || len(s.provisioning) >= 64 {
		return cipUnsupported, nil
	}
	pairID := le.Uint32(path[len(path)-4:])
	if pairID != 0 {
		if _, exists := s.panel.provisioningPairs.Load(pairID); !exists {
			return cipPathUnknown, nil
		}
	}
	if s.provisioning == nil {
		s.provisioning = make(map[uint32]uint32)
	}
	requestID := provisioningSequence.Add(1)
	s.provisioning[requestID] = replyID
	if pairID == 0 {
		pairID = requestID
		s.panel.provisioningPairs.Store(pairID, struct{}{})
		s.openedProvisioningPairs = append(s.openedProvisioningPairs, pairID)
	} else {
		s.pendingProvisioningHeartbeat = replyID
	}

	reply := le.AppendUint32(nil, requestID)
	reply = le.AppendUint32(reply, replyID)
	reply = append(reply, data[10:18]...) // Connection serial, originator vendor and originator serial.
	reply = append(reply, data[22:26]...) // O-to-T packet interval.
	reply = append(reply, data[30:34]...) // T-to-O packet interval.
	// The Messaging Kernel reads an ASCII connection-pair ID from the
	// application reply before it starts sending connected frames.
	pair := strconv.AppendUint(nil, uint64(pairID), 10)
	if len(pair)%2 != 0 {
		pair = append(pair, 0)
	}
	tracef("opened PanelView provisioning connection %d for pair %d via %v", requestID, pairID, hops)
	return cipOK, append(append(reply, byte(len(pair)/2), 0), pair...)
}

func (s *session) takeProvisioningHeartbeat(handle uint32) []byte {
	if s.pendingProvisioningHeartbeat == 0 {
		return nil
	}
	// Type 6, zero session and request IDs, nil endpoints and an empty
	// heartbeat submessage, prefixed with the final-fragment marker.
	data := []byte{0, 8, 6, 16, 0, 24, 0, 34, 6, 'n', 'i', 'l', ':', '/', '/',
		42, 6, 'n', 'i', 'l', ':', '/', '/', 48, 0, 90, 0}
	packet := make([]byte, 24+22, 24+22+len(data))
	le.PutUint16(packet, sendUnitData)
	le.PutUint16(packet[2:], uint16(22+len(data)))
	le.PutUint32(packet[4:], handle)
	cpf := packet[24:]
	le.PutUint16(cpf[6:], 2)
	le.PutUint16(cpf[8:], 0xa1)
	le.PutUint16(cpf[10:], 4)
	le.PutUint32(cpf[12:], s.pendingProvisioningHeartbeat)
	le.PutUint16(cpf[16:], 0xb1)
	le.PutUint16(cpf[18:], uint16(2+len(data)))
	le.PutUint16(cpf[20:], 1)
	s.pendingProvisioningHeartbeat = 0
	return append(packet, data...)
}

func (s *session) closeProvisioningPairs() {
	for _, pairID := range s.openedProvisioningPairs {
		s.panel.provisioningPairs.Delete(pairID)
	}
}

func (s *session) provisioningRoute(hops []hop) bool {
	if !bridgeMode {
		return len(hops) == 0
	}
	return len(hops) == 2 && hops[0].port == portBackplane && hops[0].link == moduleSlot &&
		hops[1].port == portEthernet && hops[1].link == behindAddress
}

func (s *session) connectedData(payload []byte) ([]byte, bool) {
	if len(payload) < 22 || le.Uint32(payload) != 0 ||
		le.Uint16(payload[6:]) != 2 || le.Uint16(payload[8:]) != 0xa1 || le.Uint16(payload[10:]) != 4 ||
		le.Uint16(payload[16:]) != 0xb1 ||
		int(le.Uint16(payload[18:])) != len(payload)-20 {
		return nil, false
	}
	replyID, ok := s.provisioning[le.Uint32(payload[12:])]
	if !ok {
		return nil, false
	}
	request := payload[22:]
	tracef("PanelView provisioning connected request: %d bytes", len(request))
	if bytes.Equal(request, []byte{2, 0, 0}) {
		// This acknowledges a target-initiated message and gets no reply.
		return nil, true
	}
	var response []byte
	if bytes.HasPrefix(request, []byte{0, 0x08, 6}) {
		// The firmware acknowledges a Messaging Kernel heartbeat with this
		// empty connected data reply before the provisioning session opens.
		response = []byte{2, 0, 0}
	} else {
		response = s.terminalMessage(request)
	}
	reply := append([]byte(nil), payload[:22]...)
	le.PutUint32(reply[12:], replyID)
	le.PutUint16(reply[18:], uint16(len(response)+2))
	return append(reply, response...), true
}
