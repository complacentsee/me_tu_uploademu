package main

import (
	"reflect"
	"testing"
)

func TestParseRoute(t *testing.T) {
	cases := []struct {
		name string
		path []byte
		want []hop
	}{
		{"backplane slot", []byte{0x01, 0x03}, []hop{{1, "3"}}},
		{"slot then IP on port 2", append([]byte{0x01, 0x03, 0x12, 12}, "192.168.1.20"...), []hop{{1, "3"}, {2, "192.168.1.20"}}},
		// An odd-length address is followed by one pad byte.
		{"padded IP", append(append([]byte{0x12, 11}, "10.20.0.120"...), 0x00, 0x01, 0x00), []hop{{2, "10.20.0.120"}, {1, "0"}}},
	}
	for _, c := range cases {
		got, ok := parseRoute(c.path)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, c.want)
		}
	}
}

func TestUnconnectedSendReachesTerminal(t *testing.T) {
	behindAddress = "192.168.1.20"
	panel, _ := loadFixtures("")
	s := &session{panel: panel, transfers: map[uint16]transfer{}}
	embedded := []byte{0x01, 0x02, 0x20, 0x01, 0x24, 0x01} // Get_Attributes_All, Identity instance 1
	route := append([]byte{0x01, 0x03, 0x12, 12}, "192.168.1.20"...)
	data := []byte{0x07, 0xE8}
	data = le.AppendUint16(data, uint16(len(embedded)))
	data = append(data, embedded...)
	data = append(data, byte(len(route)/2), 0)
	data = append(data, route...)
	message := append([]byte{0x52, 0x02, 0x20, 0x06, 0x24, 0x01}, data...)
	reply := s.cip(message)
	if len(reply) < 4 || reply[0] != 0x81 || reply[2] != 0 {
		t.Fatalf("reply % x", reply)
	}
	want := identityAttributes()
	if !reflect.DeepEqual(reply[4:], want) {
		t.Fatalf("identity % x, want % x", reply[4:], want)
	}

	// A route to another address is refused with "link address not available".
	data[len(data)-1] = '1'
	reply = s.cip(append([]byte{0x52, 0x02, 0x20, 0x06, 0x24, 0x01}, data...))
	if reply[0] != 0xD2 || reply[2] != 0x01 {
		t.Fatalf("unknown target reply % x", reply)
	}
}
