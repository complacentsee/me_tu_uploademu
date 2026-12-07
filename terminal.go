package main

import (
	"log"
	"strconv"
	"strings"
)

const (
	storagePath    = `\application data`
	runtimeSubpath = `\rockwell software\rsviewme\runtime`
	runtimePath    = storagePath + runtimeSubpath
	resultsPath    = runtimePath + `\results.txt`
	helperPath     = `\windows\remotehelper.dll`
	serial         = 0x12345678
)

// The simulated model. A PanelView 5000 is an HMI too (CIP device type 24) but does not run FactoryTalk
// View ME, so it has none of the ME Remote Services objects (0x4FD, 0x4FE, 0x4FF).
//
// The PanelView 5000 product code, name and revision are placeholders until they are read from real
// terminals. -product-code, -product-name and -revision override any of them, to simulate another model or
// firmware revision.
var (
	productName          = "PanelView Plus 6 1500"
	productCode   uint16 = 51
	revisionMajor byte   = 11
	revisionMinor byte   = 1
	meRuntime            = true
)

// setModel selects the simulated terminal model by -model name.
func setModel(name string) bool {
	switch name {
	case "panelview-plus-6":
	case "panelview-5000":
		productName, productCode, meRuntime = "PanelView 5510", 0x3D, false
		revisionMajor, revisionMinor = 9, 1
	default:
		return false
	}
	return true
}

// setRevision parses a -revision value, MAJOR.MINOR, each 1 to 255 as CIP allows.
func setRevision(text string) bool {
	major, minor, ok := strings.Cut(text, ".")
	if !ok {
		return false
	}
	a, errA := strconv.ParseUint(major, 10, 8)
	b, errB := strconv.ParseUint(minor, 10, 8)
	if errA != nil || errB != nil || a == 0 || b == 0 {
		return false
	}
	revisionMajor, revisionMinor = byte(a), byte(b)
	return true
}

var trace bool

func tracef(format string, args ...any) {
	if trace {
		log.Printf(format, args...)
	}
}

const (
	cipOK               = 0x00
	cipPathError        = 0x04
	cipPathUnknown      = 0x05
	cipUnsupported      = 0x08
	cipInvalidValue     = 0x09
	cipNoResources      = 0x02
	cipShortRequest     = 0x13
	cipAttributeUnknown = 0x14
)

type transfer struct {
	data      []byte
	chunkSize uint16
}

type session struct {
	panel                        *terminal
	results                      []byte
	transfers                    map[uint16]transfer
	provisioning                 map[uint32]uint32 // request connection ID to reply connection ID
	openedProvisioningPairs      []uint32
	pendingProvisioningHeartbeat uint32
}

func decodePath(path []byte) (class, instance, attribute uint16, ok bool) {
	var fields [3]uint16
	var seen [3]bool
	for len(path) >= 2 {
		segment := path[0]
		var field int
		switch segment &^ 1 {
		case 0x20:
			field = 0
		case 0x24:
			field = 1
		case 0x30:
			field = 2
		default:
			return 0, 0, 0, false
		}
		if seen[field] {
			return 0, 0, 0, false
		}
		seen[field] = true
		if segment&1 == 0 {
			fields[field] = uint16(path[1])
			path = path[2:]
		} else {
			if len(path) < 4 || path[1] != 0 {
				return 0, 0, 0, false
			}
			fields[field] = le.Uint16(path[2:])
			path = path[4:]
		}
	}
	return fields[0], fields[1], fields[2], len(path) == 0 && seen[0] && seen[1]
}

// cip handles a request that arrived directly over the encapsulation session. In bridge mode the
// session talks to the bridge; the terminal is reached only through Unconnected Send.
func (s *session) cip(message []byte) []byte {
	return s.handle(message, func(service byte, class, instance, attribute uint16, data []byte) (byte, []byte) {
		if !meRuntime && class == 6 && instance == 1 && service == 0x5b {
			return s.openProvisioning(data)
		}
		if reply := s.unconnectedSend(service, class, instance, data); reply != nil {
			return 0xFF, reply
		}
		if bridgeMode {
			return bridgeObject(service, class, instance, attribute, portEthernet)
		}
		return s.dispatch(service, class, instance, attribute, data)
	})
}

// terminalMessage handles a request addressed to the terminal, directly or through a bridge.
func (s *session) terminalMessage(message []byte) []byte {
	return s.handle(message, s.dispatch)
}

// handle decodes a message router request and builds the reply. A handler that returns status 0xFF
// supplies the complete reply itself, as Unconnected Send does with the target's reply.
func (s *session) handle(message []byte, handler func(byte, uint16, uint16, uint16, []byte) (byte, []byte)) []byte {
	reply := []byte{0x80, 0, cipShortRequest, 0}
	if len(message) > 0 {
		reply[0] |= message[0]
	}
	if len(message) < 2 {
		return reply
	}
	end := 2 + int(message[1])*2
	if end > len(message) {
		return reply
	}
	class, instance, attribute, ok := decodePath(message[2:end])
	if !ok {
		reply[2] = cipPathError
		return reply
	}
	status, value := handler(message[0], class, instance, attribute, message[end:])
	if status == 0xFF {
		return value
	}
	reply[2] = status
	return append(reply, value...)
}

func (s *session) dispatch(service byte, class, instance, attribute uint16, data []byte) (byte, []byte) {
	if service != 0x53 && class != 0x04fd && class != 0x04fe {
		tracef("request service 0x%02x class 0x%x instance %d attribute %d", service, class, instance, attribute)
	}
	switch {
	case class == 1 && instance == 1 && service == 1:
		return cipOK, identityAttributes()
	case class == 1 && instance == 1 && service == 0x0e:
		if attribute == 101 {
			return cipOK, []byte{1, 0}
		}
		return cipAttributeUnknown, nil
	case !meRuntime && (class == 0x04fd || class == 0x04fe || class == 0x04ff):
		tracef("no ME runtime: class 0x%x does not exist", class)
		return cipPathUnknown, nil
	case class == 0x04fe && instance == 0 && service == 0x51:
		return cipOK, s.registry(data)
	case class == 0x04fd && instance == 0 && service == 0x50:
		return cipOK, s.helper(data)
	case class == 0x04ff:
		return s.fileTransfer(service, instance, data)
	case class == 0xF4 || class == 0xF5:
		return portObjects(service, class, instance, attribute, portEthernet, interfaceIP(), identityAttributes)
	default:
		tracef("unsupported service 0x%02x class 0x%x instance %d attribute %d", service, class, instance, attribute)
		return unsupported(class)
	}
}

func terminatedFields(data []byte, count int) ([]string, bool) {
	fields := strings.Split(string(data), "\x00")
	if len(fields) != count+1 || fields[count] != "" {
		return nil, false
	}
	return fields[:count], true
}

func textResponse(headerSize int, value string) []byte {
	response := make([]byte, headerSize, headerSize+len(value)+1)
	return append(append(response, value...), 0)
}

func functionError() []byte { return []byte{1, 0, 0, 0} }

func (s *session) registry(data []byte) []byte {
	fields, ok := terminatedFields(data, 1)
	if !ok {
		return functionError()
	}
	const rockwell = `hkey_local_machine\software\rockwell software\`
	const identity = rockwell + `rslinxng\cip identity\`
	key := strings.ToLower(fields[0])
	value, kind := "", regString
	switch key {
	case rockwell + `rsview enterprise\meversion`:
		value = "11.00.25.230"
	case identity + "majorrevision":
		value, kind = "11", regDword
	case identity + "minorrevision", identity + "vendor":
		value, kind = "1", regDword
	case identity + "productcode":
		value, kind = "51", regDword
	case identity + "productname":
		value = productName
	case identity + "producttype":
		value, kind = "24", regDword
	case identity + "serialnumber":
		value, kind = strconv.Itoa(serial), regDword
	case rockwell + `rsviewme\startup options\currentapp`:
		if internal := s.panel.internal(); len(internal.names) != 0 {
			value = runtimePath + `\` + internal.names[0]
		}
	default:
		tracef("registry read %s -> not found", fields[0])
		return functionError()
	}
	tracef("registry read %s -> %q", fields[0], value)
	// Reply: result (0), value type, then the value as decimal or plain text.
	// FactoryTalk Linx Remote Services maps type 3 to a DWORD and 8 to a string.
	// Without the type, the ME Transfer Utility rejects the value.
	response := textResponse(8, value)
	le.PutUint32(response[4:], kind)
	return response
}

const (
	regDword  uint32 = 3
	regString uint32 = 8
)

// utf16le encodes ASCII text the way RemoteHelper on Windows CE writes Results.txt:
// UTF-16LE without a byte order mark. The ME Transfer Utility reads it as wide text;
// pymeu drops the zero bytes, so both clients parse it.
func utf16le(text string) []byte {
	out := make([]byte, 0, 2*len(text))
	for i := 0; i < len(text); i++ {
		out = append(out, text[i], 0)
	}
	return out
}

func terminalPath(path string) string {
	return strings.ToLower(strings.ReplaceAll(path, "/", `\`))
}

// storageFor returns the present storage whose root or runtime folder is dir.
func (s *session) storageFor(dir string) *storage {
	dir = strings.TrimRight(dir, `\`)
	for _, st := range s.panel.storages {
		if st.present && (dir == st.root || dir == st.runtime()) {
			return st
		}
	}
	return nil
}

func (s *session) file(path string) ([]byte, bool) {
	if path == resultsPath {
		return s.results, s.results != nil
	}
	for _, st := range s.panel.storages {
		if !st.present {
			continue
		}
		if name, ok := strings.CutPrefix(path, st.runtime()+`\`); ok {
			data, exists := st.files[name]
			return data, exists
		}
	}
	return nil, false
}

func (s *session) helper(data []byte) []byte {
	fields, ok := terminatedFields(data, 3)
	if !ok || terminalPath(fields[0]) != helperPath {
		tracef("helper %q rejected", data)
		return functionError()
	}
	reply := s.helperCall(fields[1], terminalPath(fields[2]))
	if trace {
		if len(reply) > 4 {
			log.Printf("helper %s(%s) -> %q", fields[1], fields[2], reply[4:len(reply)-1])
		} else {
			log.Printf("helper %s(%s) -> error", fields[1], fields[2])
		}
	}
	return reply
}

func (s *session) helperCall(function, path string) []byte {
	value := "1"
	switch function {
	case "FileExists":
		_, exists := s.file(path)
		if !exists && path != helperPath && s.storageFor(path) == nil {
			value = "0"
		}
	case "FileSize":
		file, exists := s.file(path)
		if !exists {
			return functionError()
		}
		value = strconv.Itoa(len(file))
	case "GetVersion":
		if path != helperPath {
			return functionError()
		}
		value = "11.00.00"
	case "StorageExists", "FreeSpace":
		if s.storageFor(path) == nil {
			value = "0"
		} else if function == "FreeSpace" {
			value = "67108864"
		}
	case "FileBrowse":
		// Argument: <runtime folder>\*.mer:<separator>:<results file>
		pattern, ok := strings.CutSuffix(path, `::`+resultsPath)
		if !ok {
			return functionError()
		}
		if pattern == `\temp\~mer.00\*.med` {
			s.results = []byte{}
			break
		}
		dir, ok := strings.CutSuffix(pattern, `\*.mer`)
		st := s.storageFor(dir)
		if !ok || st == nil || strings.TrimRight(dir, `\`) != st.runtime() {
			return functionError()
		}
		s.results = utf16le(strings.Join(st.names, ":"))
	case "DeleteRemFile":
		if path != resultsPath {
			return functionError()
		}
		s.results = nil
	default:
		return functionError()
	}
	return textResponse(4, value)
}

func (s *session) fileTransfer(service byte, instance uint16, data []byte) (byte, []byte) {
	switch service {
	case 0x08: // Create an upload instance.
		if instance != 0 || len(data) < 5 || data[0] != 0 {
			return cipInvalidValue, nil
		}
		chunkSize := le.Uint16(data[2:])
		fields, ok := terminatedFields(data[4:], 1)
		if !ok || chunkSize == 0 || chunkSize > 2000 {
			return cipInvalidValue, nil
		}
		file, exists := s.file(terminalPath(fields[0]))
		tracef("upload open %s (chunk %d) exists=%v", fields[0], chunkSize, exists)
		if !exists {
			return cipPathUnknown, nil
		}
		for id := uint16(1); id <= 64; id++ {
			if _, exists := s.transfers[id]; exists {
				continue
			}
			s.transfers[id] = transfer{file, chunkSize}
			reply := le.AppendUint16(make([]byte, 4, 12), id)
			reply = le.AppendUint16(reply, chunkSize)
			return cipOK, le.AppendUint32(reply, uint32(len(file)))
		}
		return cipNoResources, nil
	case 0x53: // Read a 1-based chunk, including the explicit EOF marker.
		current, exists := s.transfers[instance]
		if !exists {
			return cipPathUnknown, nil
		}
		if len(data) != 4 || le.Uint32(data) == 0 {
			return cipInvalidValue, nil
		}
		number := le.Uint32(data)
		start := uint64(number-1) * uint64(current.chunkSize)
		if start >= uint64(len(current.data)) {
			return cipOK, []byte{0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0xff, 0xff}
		}
		end := min(start+uint64(current.chunkSize), uint64(len(current.data)))
		reply := le.AppendUint32(make([]byte, 4, 10+int(end-start)), number)
		reply = le.AppendUint16(reply, uint16(end-start))
		return cipOK, append(reply, current.data[start:end]...)
	case 0x09:
		if _, exists := s.transfers[instance]; !exists {
			return cipPathUnknown, nil
		}
		delete(s.transfers, instance)
		return cipOK, nil
	default:
		return cipUnsupported, nil
	}
}
