package main

import (
	"bytes"
	"strconv"
	"testing"
)

func TestProvisioningConnectedIdentity(t *testing.T) {
	state := session{}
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

	le.PutUint32(frame[12:], 0)
	if _, ok := state.connectedData(frame); ok {
		t.Fatal("accepted a connected frame with an unknown connection ID")
	}
}
