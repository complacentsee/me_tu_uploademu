package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// moduleSlot is the backplane slot of the module that leads to the terminal. Requests routed to other
// slots, apart from the bridge's own slot 0, find no module.
var moduleSlot = "3"

// interfaceIP is the address the device reports in its TCP/IP Interface object: -advertise-ip when set,
// otherwise the -listen address.
func interfaceIP() net.IP {
	if advertiseIP != nil {
		return advertiseIP
	}
	return listenIP
}

var listenIP = net.IPv4zero

// moduleIP is the address the module in -module-slot reports on its Ethernet port: host 1 of the -behind
// network, so that an FT Linx browse of that port scans the network where the terminal is. A slot number
// as -behind has no network, so the module reports the bridge's address.
func moduleIP() net.IP {
	if ip := net.ParseIP(behindAddress).To4(); ip != nil {
		return net.IPv4(ip[0], ip[1], ip[2], 1).To4()
	}
	return interfaceIP()
}

// Routing: the simulator can stand in for an EtherNet/IP bridge such as a 1756-EN2T. Requests that
// FactoryTalk Linx routes through it arrive as a CIP Unconnected Send (Connection Manager, class 6,
// service 0x52) whose route path ends at the terminal. The terminal sits behind the bridge at the
// address given by -behind, for example "192.168.1.20" on a second Ethernet port, or "2" for a
// backplane slot.

var (
	bridgeMode    bool   // present the bridge identity to direct requests and discovery
	behindAddress string // final route hop that reaches the terminal
)

const (
	bridgeProductName = "1756-EN2T/D"
	bridgeSerial      = 0x0BADC0DE
	serviceUnconnSend = 0x52
	classConnManager  = 0x06
)

// bridgeIdentity is the Identity object of a 1756-EN2T: vendor 1, communications adapter (12),
// product code 166, revision 10.11.
func bridgeIdentity() []byte { return en2tIdentity(bridgeSerial) }

// moduleIdentity is the module in -module-slot: another 1756-EN2T with its own serial number. FT Linx
// tracks devices by identity, so two modules must not share a serial.
func moduleIdentity() []byte { return en2tIdentity(bridgeSerial + 1) }

func en2tIdentity(serial uint32) []byte {
	identity := []byte{1, 0, 12, 0, 166, 0, 10, 11, 0, 0}
	identity = le.AppendUint32(identity, serial)
	return append(append(identity, byte(len(bridgeProductName))), bridgeProductName...)
}

// hop is one port segment of a route path: leave by port, go to link (a slot number or an address).
type hop struct {
	port uint16
	link string
}

func (h hop) String() string { return fmt.Sprintf("port %d -> %s", h.port, h.link) }

// parseRoute decodes CIP port segments (Vol. 1, C-1.4.2).
func parseRoute(path []byte) ([]hop, bool) {
	var hops []hop
	for len(path) > 0 {
		segment := path[0]
		if segment&0xE0 != 0 { // not a port segment
			return nil, false
		}
		extendedLink := segment&0x10 != 0
		port := uint16(segment & 0x0F)
		used := 1
		if port == 0x0F { // extended port identifier follows
			if len(path) < used+2 {
				return nil, false
			}
			port = le.Uint16(path[used:])
			used += 2
		}
		if extendedLink { // link address size, then the address, for example an IP address in ASCII
			if len(path) < used+1 || len(path) < used+1+int(path[used]) {
				return nil, false
			}
			size := int(path[used])
			hops = append(hops, hop{port, string(path[used+1 : used+1+size])})
			used += 1 + size
		} else {
			if len(path) < used+1 {
				return nil, false
			}
			hops = append(hops, hop{port, strconv.Itoa(int(path[used]))})
			used++
		}
		if used%2 == 1 { // each segment is padded to an even length
			used++
		}
		if used > len(path) {
			used = len(path)
		}
		path = path[used:]
	}
	return hops, len(hops) > 0
}

// unconnectedSend handles a routed request. It returns the reply to send, or nil when the message
// is not an Unconnected Send.
func (s *session) unconnectedSend(service byte, class, instance uint16, data []byte) []byte {
	if service != serviceUnconnSend || class != classConnManager || instance != 1 {
		return nil
	}
	fail := func(status byte, extended uint16) []byte {
		reply := []byte{serviceUnconnSend | 0x80, 0, status, 1}
		return le.AppendUint16(reply, extended)
	}
	// Priority/tick, timeout ticks, message size, message, pad, route size (words), reserved, route.
	if len(data) < 4 {
		return fail(cipShortRequest, 0)
	}
	size := int(le.Uint16(data[2:]))
	if len(data) < 4+size {
		return fail(cipShortRequest, 0)
	}
	embedded := data[4 : 4+size]
	rest := data[4+size:]
	if size%2 == 1 && len(rest) > 0 {
		rest = rest[1:]
	}
	if len(rest) < 2 {
		return fail(cipShortRequest, 0)
	}
	routeWords := int(rest[0])
	if len(rest) < 2+routeWords*2 {
		return fail(cipShortRequest, 0)
	}
	hops, ok := parseRoute(rest[2 : 2+routeWords*2])
	if !ok {
		tracef("unconnected send with an undecodable route % x", rest[2:2+routeWords*2])
		return fail(cipPathError, 0)
	}
	last := hops[len(hops)-1]
	route := make([]string, len(hops))
	for i, h := range hops {
		route[i] = h.String()
	}

	// Only -module-slot holds a module that forwards further, so a route can leave the backplane only through
	// that slot: an earlier backplane hop to any other slot finds no module.
	for _, h := range hops[:len(hops)-1] {
		if h.port == portBackplane && h.link != moduleSlot {
			tracef("routed through empty slot %s via [%s]", h.link, strings.Join(route, ", "))
			return fail(0x01, 0x0311)
		}
	}

	switch {
	case strings.EqualFold(last.link, behindAddress):
		if len(embedded) > 0 && embedded[0] != 0x53 {
			tracef("routed to terminal via [%s]", strings.Join(route, ", "))
		}
		return s.handle(embedded, s.routedTerminal)
	case last.link == "0" || last.link == moduleSlot:
		tracef("routed to backplane slot %s via [%s]", last.link, strings.Join(route, ", "))
		return s.moduleMessage(embedded, last.link)
	case isSlot(last.link):
		// An empty slot: general status 0x01, extended 0x0311 (port not available or no module).
		return fail(0x01, 0x0311)
	default:
		tracef("routed to unknown target %s via [%s]", last.link, strings.Join(route, ", "))
		// General status 0x01, extended 0x0312: link address not available.
		return fail(0x01, 0x0312)
	}
}

func isSlot(link string) bool {
	n, err := strconv.Atoi(link)
	return err == nil && n >= 0 && n < 32
}

// moduleMessage answers a request routed to a backplane slot: slot 0 is the bridge itself, -module-slot
// the module that leads to the terminal. Both are reached through their backplane port.
func (s *session) moduleMessage(message []byte, slot string) []byte {
	return s.handle(message, func(service byte, class, instance, attribute uint16, data []byte) (byte, []byte) {
		if slot == "0" {
			return portObjects(service, class, instance, attribute, portBackplane, interfaceIP(), bridgeIdentity)
		}
		return portObjects(service, class, instance, attribute, portBackplane, moduleIP(), moduleIdentity)
	})
}

// Bridge ports: instance 1 is the backplane (port 1), instance 2 the Ethernet port (port 2).
const (
	portBackplane     = 1
	portEthernet      = 2
	cipObjectMissing  = 0x16
	portTypeBackplane = 1 // ControlBus
	portTypeEtherNet  = 4
)

// bridgeObject answers the objects FactoryTalk Linx reads from a bridge before routing through it:
// Identity, Port (0xF4) and TCP/IP Interface (0xF5). entryPort is the port the request arrived on, which
// FT Linx reads as the Port object's Entry Port attribute to work out where a route leaves.
func bridgeObject(service byte, class, instance, attribute uint16, entryPort uint16) (byte, []byte) {
	return portObjects(service, class, instance, attribute, entryPort, interfaceIP(), bridgeIdentity)
}

// portObjects answers Identity (from identity), Port and TCP/IP Interface requests for a device that
// reports ip as its address.
func portObjects(service byte, class, instance, attribute uint16, entryPort uint16, ip net.IP, identity func() []byte) (byte, []byte) {
	switch {
	case class == 1 && instance == 1 && service == 1:
		return cipOK, identity()
	case class == 1 && instance == 1 && service == 0x0e:
		return cipAttributeUnknown, nil
	case class == 0xF4 && instance == 0 && service == 1:
		// Revision, max instance, number of instances, entry port, then type and number of each port.
		reply := le.AppendUint16(nil, 2)
		reply = le.AppendUint16(reply, 2)
		reply = le.AppendUint16(reply, 2)
		reply = le.AppendUint16(reply, entryPort)
		reply = le.AppendUint16(reply, 0) // instance 0 placeholder in the port instance info array
		reply = le.AppendUint16(reply, 0)
		reply = le.AppendUint16(reply, portTypeBackplane)
		reply = le.AppendUint16(reply, portBackplane)
		reply = le.AppendUint16(reply, portTypeEtherNet)
		return cipOK, le.AppendUint16(reply, portEthernet)
	case class == 0xF4 && instance == 0 && service == 0x0e:
		switch attribute {
		case 1:
			return cipOK, le.AppendUint16(nil, 2)
		case 2, 3:
			return cipOK, le.AppendUint16(nil, 2)
		case 8:
			return cipOK, le.AppendUint16(nil, entryPort)
		}
		return cipAttributeUnknown, nil
	case class == 0xF4 && (instance == 1 || instance == 2) && service == 1:
		// Port type, port number, link object path (size in words, then the path), port name, and the
		// node address as a padded port segment: this module's slot on the backplane, or its IP address.
		var reply []byte
		if instance == 1 {
			reply = le.AppendUint16(reply, portTypeBackplane)
			reply = le.AppendUint16(reply, portBackplane)
			reply = append(le.AppendUint16(reply, 2), 0x20, 0x66, 0x24, 0x01) // vendor backplane object
			reply = append(reply, byte(len("Backplane")))
			reply = append(reply, "Backplane"...)
			reply = append(reply, 0) // pad the short string to an even length
			reply = append(le.AppendUint16(reply, 1), 0x01, 0x00)
		} else {
			reply = le.AppendUint16(reply, portTypeEtherNet)
			reply = le.AppendUint16(reply, portEthernet)
			reply = append(le.AppendUint16(reply, 2), 0x20, 0xF5, 0x24, 0x01) // TCP/IP Interface object
			reply = append(reply, 1, 'A')
			address := ip.String()
			segment := append([]byte{0x12, byte(len(address))}, address...)
			if len(segment)%2 == 1 {
				segment = append(segment, 0)
			}
			reply = append(le.AppendUint16(reply, uint16(len(segment)/2)), segment...)
		}
		return cipOK, reply
	case class == 0xF4 && (instance == 1 || instance == 2) && service == 0x0e:
		portType, portNumber, name := uint16(portTypeBackplane), uint16(portBackplane), "Backplane"
		if instance == 2 {
			portType, portNumber, name = portTypeEtherNet, portEthernet, "A"
		}
		switch attribute {
		case 1:
			return cipOK, le.AppendUint16(nil, portType)
		case 2:
			return cipOK, le.AppendUint16(nil, portNumber)
		case 4:
			return cipOK, append([]byte{byte(len(name))}, name...)
		}
		return cipAttributeUnknown, nil
	case class == 0xF4 && service == 0x0e:
		return cipObjectMissing, nil
	case class == 0xF5 && instance == 1 && service == 0x0e && attribute == 5:
		// Interface configuration: IP address, netmask, gateway and two name servers as UDINTs, which CIP
		// sends little-endian, then an empty domain name. FT Linx compares the IP address with the address
		// it connects to and records a NAT private address when they differ.
		var reply []byte
		for _, address := range []net.IP{ip, net.IPv4(255, 255, 255, 0), net.IPv4zero, net.IPv4zero, net.IPv4zero} {
			reply = le.AppendUint32(reply, binary.BigEndian.Uint32(address.To4()))
		}
		return cipOK, append(reply, 0, 0)
	default:
		tracef("bridge: unsupported service 0x%02x class 0x%x instance %d attribute %d", service, class, instance, attribute)
		return unsupported(class)
	}
}

// unsupported is the reply a device gives for a request it does not handle: "path destination unknown"
// (0x05) for an object class it does not have, which FactoryTalk Linx's status polls expect, and "service
// not supported" (0x08) for an unknown service of a class it has.
func unsupported(class uint16) (byte, []byte) {
	switch class {
	case 0x01, 0x06, 0xF4, 0xF5, 0x04FD, 0x04FE, 0x04FF:
		return cipUnsupported, nil
	}
	return cipPathUnknown, nil
}

// routedTerminal handles a request that reached the terminal through a bridge. FT Linx reads the target's
// Port and TCP/IP objects before it opens a routed connection, so the terminal answers them, reporting the
// address it is reached at so that FT Linx does not mistake it for a device behind NAT.
func (s *session) routedTerminal(service byte, class, instance, attribute uint16, data []byte) (byte, []byte) {
	if class == 0xF4 || class == 0xF5 {
		ip := net.ParseIP(behindAddress).To4()
		if ip == nil {
			ip = interfaceIP()
		}
		return portObjects(service, class, instance, attribute, portEthernet, ip, identityAttributes)
	}
	return s.dispatch(service, class, instance, attribute, data)
}
