package main

import (
	"bytes"
	"testing"
)

func TestProvisioningConnectedIdentity(t *testing.T) {
	state := session{}
	request := make([]byte, 36)
	le.PutUint32(request[6:], 42)
	request[34], request[35] = 0x93, 6
	request = append(request, 0x21, 0, 9, 4, 0x24, 1, 0x80, 2, 0, 0, 0, 0)
	status, opened := state.openProvisioning(request)
	if status != cipOK || len(opened) != 26 || le.Uint32(opened[4:]) != 42 {
		t.Fatalf("unexpected open reply: status %02x, payload %x", status, opened)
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
