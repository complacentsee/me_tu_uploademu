package main

import (
	"bytes"
	"strconv"
	"testing"
)

func TestProvisioningConnectedIdentity(t *testing.T) {
	state := session{panel: &terminal{}}
	request := make([]byte, 40)
	le.PutUint32(request[6:], 42)
	le.PutUint32(request[26:], 0x42000fa2)
	le.PutUint32(request[34:], 0x42000fa2)
	request[38], request[39] = 0x93, 6
	request = append(request, 0x21, 0, 9, 4, 0x24, 1, 0x80, 2, 0, 0, 0, 0)
	if status, _ := state.openProvisioning(request[:39]); status != cipShortRequest {
		t.Fatalf("accepted truncated Large Forward Open fields, status %02x", status)
	}
	status, opened := state.openProvisioning(request)
	if status != cipOK || len(opened) < 28 || le.Uint32(opened[4:]) != 42 {
		t.Fatalf("unexpected open reply: status %02x, payload %x", status, opened)
	}
	if int(opened[24])*2 != len(opened)-26 || string(bytes.TrimRight(opened[26:], "\x00")) != strconv.FormatUint(uint64(le.Uint32(opened)), 10) {
		t.Fatalf("missing application connection-pair ID: %x", opened)
	}
	le.PutUint32(request[6:], 43)
	status, second := state.openProvisioning(request)
	if status != cipOK || len(second) < 28 || le.Uint32(second) == le.Uint32(opened) ||
		le.Uint32(second[4:]) != 43 {
		t.Fatalf("unexpected second open reply: status %02x, payload %x", status, second)
	}
	peer := session{panel: state.panel}
	request[38] = 0x13
	le.PutUint32(request[len(request)-4:], le.Uint32(opened))
	status, paired := peer.openProvisioning(request)
	if status != cipOK || len(paired) < 28 || !bytes.Equal(paired[26:], opened[26:]) {
		t.Fatalf("second TCP session did not join the connection pair: status %02x, payload %x", status, paired)
	}
	outgoing := peer.takeProvisioningHeartbeat(70)
	if len(outgoing) < 49 || le.Uint16(outgoing) != sendUnitData || le.Uint32(outgoing[4:]) != 70 ||
		le.Uint32(outgoing[36:]) != 43 || !bytes.Equal(outgoing[46:49], []byte{0, 8, 6}) {
		t.Fatalf("unexpected outbound heartbeat: %x", outgoing)
	}
	if peer.takeProvisioningHeartbeat(70) != nil {
		t.Fatal("outbound heartbeat remained pending after sending")
	}

	frame := make([]byte, 22)
	le.PutUint16(frame[6:], 2)
	le.PutUint16(frame[8:], 0xa1)
	le.PutUint16(frame[10:], 4)
	le.PutUint32(frame[12:], le.Uint32(opened))
	le.PutUint16(frame[16:], 0xb1)
	le.PutUint16(frame[18:], 8)
	le.PutUint16(frame[20:], 7)
	frame = append(frame, 1, 2, 0x20, 1, 0x24, 1)
	reply, ok := state.connectedData(frame)
	if !ok || le.Uint32(reply[12:]) != 42 || le.Uint16(reply[20:]) != 7 ||
		!bytes.Equal(reply[22:], append([]byte{0x81, 0, 0, 0}, identityAttributes()...)) {
		t.Fatalf("unexpected connected reply: %x", reply)
	}

	heartbeat := append(append([]byte(nil), frame[:22]...), 0, 0x08, 6, 0x10, 0, 0x18, 0, 0x5a, 0)
	le.PutUint16(heartbeat[18:], uint16(len(heartbeat)-20))
	reply, ok = state.connectedData(heartbeat)
	if !ok || !bytes.Equal(reply[22:], []byte{2, 0, 0}) {
		t.Fatalf("unexpected heartbeat acknowledgement: %x", reply)
	}
	ack := append(append([]byte(nil), frame[:22]...), 2, 0, 0)
	le.PutUint16(ack[18:], uint16(len(ack)-20))
	if reply, accepted := state.connectedData(ack); !accepted || reply != nil {
		t.Fatalf("acknowledgement should not generate a reply: %x", reply)
	}

	le.PutUint32(frame[12:], 0)
	if _, ok := state.connectedData(frame); ok {
		t.Fatal("accepted a connected frame with an unknown connection ID")
	}
}
