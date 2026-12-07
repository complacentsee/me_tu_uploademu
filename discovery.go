package main

import (
	"encoding/binary"
	"log"
	"net"
	"strconv"
)

const (
	listServices = 0x04
	listIdentity = 0x63
	deviceState  = 0x03 // Operational
)

// advertiseIP, when set, replaces the address reported in ListIdentity. A device
// behind NAT reports its private address, so set this to simulate one.
var advertiseIP net.IP

// identityAttributes returns the Identity object attributes from vendor ID to
// product name, as Get_Attributes_All and ListIdentity encode them.
func identityAttributes() []byte {
	identity := le.AppendUint16([]byte{1, 0, 24, 0}, productCode)
	identity = append(identity, revisionMajor, revisionMinor, 0, 0)
	identity = le.AppendUint32(identity, serial)
	return append(append(identity, byte(len(productName))), productName...)
}

// listIdentityReply builds the CIP Identity item that answers ListIdentity over UDP or TCP.
// local is the address the device is reached on, reported unless -advertise-ip is set.
func listIdentityReply(local net.IP, port int) []byte {
	if advertiseIP != nil {
		local = advertiseIP
	}
	ip4 := local.To4()
	if ip4 == nil {
		ip4 = net.IPv4zero.To4()
	}
	item := le.AppendUint16(nil, 1) // encapsulation protocol version
	// The socket address is big-endian, as in struct sockaddr_in.
	item = binary.BigEndian.AppendUint16(item, 2) // AF_INET
	item = binary.BigEndian.AppendUint16(item, uint16(port))
	item = append(item, ip4...)
	item = append(item, make([]byte, 8)...)
	if bridgeMode {
		item = append(item, bridgeIdentity()...)
	} else {
		item = append(item, identityAttributes()...)
	}
	item = append(item, deviceState)

	reply := le.AppendUint16(nil, 1)       // item count
	reply = le.AppendUint16(reply, 0x000c) // CIP Identity
	reply = le.AppendUint16(reply, uint16(len(item)))
	return append(reply, item...)
}

func listServicesReply() []byte {
	item := le.AppendUint16(nil, 1)     // protocol version
	item = le.AppendUint16(item, 0x120) // CIP over TCP, class 0/1 over UDP
	name := make([]byte, 16)
	copy(name, "Communications")
	item = append(item, name...)

	reply := le.AppendUint16(nil, 1)
	reply = le.AppendUint16(reply, 0x0100)
	reply = le.AppendUint16(reply, uint16(len(item)))
	return append(reply, item...)
}

// serveDiscovery answers ListIdentity and ListServices over UDP, unicast or broadcast.
func serveDiscovery(address string) {
	conn, err := net.ListenPacket("udp4", address)
	if err != nil {
		log.Printf("UDP discovery disabled: %v", err)
		return
	}
	log.Printf("Answering ListIdentity on udp %s", conn.LocalAddr())
	_, portText, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(portText)
	buffer := make([]byte, 1500)
	for {
		n, peer, err := conn.ReadFrom(buffer)
		if err != nil {
			log.Printf("UDP discovery stopped: %v", err)
			return
		}
		if n < 24 || int(le.Uint16(buffer[2:]))+24 != n {
			continue
		}
		header := append([]byte(nil), buffer[:24]...)
		var reply []byte
		switch le.Uint16(header) {
		case listIdentity:
			reply = listIdentityReply(sourceIPFor(peer), port)
		case listServices:
			reply = listServicesReply()
		default:
			continue // Other commands are not valid over UDP.
		}
		tracef("udp %s from %s", map[uint16]string{listIdentity: "ListIdentity", listServices: "ListServices"}[le.Uint16(header)], peer)
		le.PutUint16(header[2:], uint16(len(reply)))
		clear(header[4:12]) // session handle and status
		clear(header[20:])  // options; the sender context at 12–19 is echoed
		if _, err := conn.WriteTo(append(header, reply...), peer); err != nil {
			tracef("udp reply to %s failed: %v", peer, err)
		}
	}
}

// sourceIPFor returns the local address the system would use to reach peer. A socket
// bound to the wildcard address cannot otherwise tell which interface a request used.
// Dialing UDP sends nothing.
func sourceIPFor(peer net.Addr) net.IP {
	c, err := net.Dial("udp4", peer.String())
	if err != nil {
		return nil
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP
}

// discoveryAddress derives the UDP bind address from the TCP listen address. Broadcasts
// reach only a wildcard socket on Linux, so bind all interfaces unless the TCP listener is
// loopback, in which case discovery stays on loopback too.
func discoveryAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return listen
	}
	return net.JoinHostPort("0.0.0.0", port)
}
