package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// storage is one terminal storage location and the runtime files it holds.
type storage struct {
	label   string
	root    string // lower-case terminal path, e.g. `\application data`
	present bool
	files   map[string][]byte
	names   []string
}

func (s *storage) runtime() string { return s.root + runtimeSubpath }

type terminal struct {
	storages          []*storage // internal first
	application       *pv5kApplication
	provisioningPairs sync.Map // pair ID to presence, shared across the terminal's TCP sessions
}

func (t *terminal) internal() *storage { return t.storages[0] }

// External storage fixtures live in these subdirectories of -mer-dir. A missing
// subdirectory means the card or drive is not inserted. The roots are the paths the
// ME Transfer Utility (METUDeviceAccess) uses for a PanelView Plus 6.
var externalStorages = []struct{ dir, label, root string }{
	{"external1", "External Storage 1", `\storage card2`},
	{"external2", "External Storage 2", `\usb storage`},
}

func loadFixtures(dir string) (*terminal, error) {
	internal := &storage{label: "Internal Storage", root: storagePath, present: true, files: make(map[string][]byte)}
	panel := &terminal{storages: []*storage{internal}}
	if dir == "" {
		internal.names = []string{"Demo.mer"}
		internal.files["demo.mer"] = bytes.Repeat([]byte("PanelView backup test fixture\n"), 200)
		for _, e := range externalStorages {
			panel.storages = append(panel.storages, &storage{label: e.label, root: e.root, files: map[string][]byte{}})
		}
		return panel, nil
	}
	if err := loadStorage(internal, dir); err != nil {
		return nil, err
	}
	for _, e := range externalStorages {
		ext := &storage{label: e.label, root: e.root, files: make(map[string][]byte)}
		sub := filepath.Join(dir, e.dir)
		if info, err := os.Stat(sub); err == nil && info.IsDir() {
			ext.present = true
			if err := loadStorage(ext, sub); err != nil {
				return nil, err
			}
		}
		panel.storages = append(panel.storages, ext)
	}
	return panel, nil
}

func loadStorage(panel *storage, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(name), ".mer") {
			continue
		}
		key := strings.ToLower(name)
		if _, exists := panel.files[key]; exists {
			return fmt.Errorf("duplicate terminal filename %q", name)
		}
		// pymeu decodes Results.txt byte by byte and uses ':' as a separator.
		if strings.ContainsAny(name, `<>:"/\|?*`) ||
			strings.ContainsFunc(name, func(r rune) bool { return r < 32 || r > 126 }) {
			return fmt.Errorf("fixture name %q must be ASCII and valid on Windows", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if uint64(len(data)) > uint64(^uint32(0)) {
			return fmt.Errorf("fixture %q exceeds the protocol's file size limit", name)
		}
		panel.names = append(panel.names, name)
		panel.files[key] = data
	}
	slices.Sort(panel.names)
	return nil
}

func main() {
	address := flag.String("listen", "127.0.0.1:44818", "EtherNet/IP TCP listen address")
	dir := flag.String("mer-dir", "", "directory of .MER fixtures for internal storage; subdirectories external1 and external2 hold External Storage 1 and 2. Defaults to a generated demo")
	runtimeBundle := flag.String("pv5k-application", "", "View Designer .vpdr runtime bundle to preload in the PanelView 5000 model")
	flag.BoolVar(&trace, "trace", false, "log each registry, helper and file transfer request")
	udp := flag.Bool("udp", true, "answer ListIdentity and ListServices on UDP for discovery, on all interfaces unless -listen is loopback")
	advertise := flag.String("advertise-ip", "", "IPv4 address reported in ListIdentity instead of the local one; set a private address to simulate NAT")
	flag.BoolVar(&bridgeMode, "bridge", false, "present a 1756-EN2T bridge; the terminal is reachable only through Unconnected Send to -behind")
	flag.StringVar(&behindAddress, "behind", "192.168.1.20", "final route hop (an address or a backplane slot) at which routed requests reach the terminal")
	flag.StringVar(&moduleSlot, "module-slot", "3", "backplane slot of the bridge module that leads to the terminal; other slots except 0 are empty")
	model := flag.String("model", "panelview-plus-6", "terminal model: panelview-plus-6, or panelview-5000, an HMI without the FactoryTalk View ME runtime")
	code := flag.Uint("product-code", 0, "CIP product code to report instead of the model's")
	name := flag.String("product-name", "", "CIP product name to report instead of the model's")
	revision := flag.String("revision", "", "CIP revision MAJOR.MINOR to report instead of the model's, for example 10.1")
	flag.Parse()
	if !setModel(*model) {
		log.Fatalf("-model %q is not panelview-plus-6 or panelview-5000", *model)
	}
	if *code > 0xFFFF {
		log.Fatalf("-product-code %d does not fit in 16 bits", *code)
	} else if *code != 0 {
		productCode = uint16(*code)
	}
	if len(*name) > 32 {
		log.Fatalf("-product-name %q is longer than 32 characters", *name)
	} else if *name != "" {
		productName = *name
	}
	if *revision != "" && !setRevision(*revision) {
		log.Fatalf("-revision %q is not MAJOR.MINOR with each from 1 to 255", *revision)
	}
	if host, _, err := net.SplitHostPort(*address); err == nil {
		if ip := net.ParseIP(host).To4(); ip != nil {
			listenIP = ip
		}
	}

	if *advertise != "" {
		if advertiseIP = net.ParseIP(*advertise).To4(); advertiseIP == nil {
			log.Fatalf("-advertise-ip %q is not an IPv4 address", *advertise)
		}
	}

	panel, err := loadFixtures(*dir)
	if err != nil {
		log.Fatal(err)
	}
	if *runtimeBundle != "" {
		if meRuntime {
			log.Fatal("-pv5k-application requires -model panelview-5000")
		}
		panel.application, err = loadPV5KApplication(*runtimeBundle)
		if err != nil {
			log.Fatalf("load PanelView 5000 application: %v", err)
		}
		log.Printf("Loaded PanelView 5000 runtime %q (%d bytes, SHA-256 %x)", panel.application.name,
			len(panel.application.bundle), panel.application.digest)
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	log.Printf("PanelView simulator listening on %s", listener.Addr())
	log.Printf("  identity: %s, product code %d, revision %d.%d, ME runtime %v", productName, productCode, revisionMajor, revisionMinor, meRuntime)
	if bridgeMode {
		log.Printf("  bridge mode: %s; the terminal answers only through Unconnected Send to %s", bridgeProductName, behindAddress)
	} else {
		log.Printf("  routed requests reach the terminal through Unconnected Send to %s", behindAddress)
	}
	if *udp {
		go serveDiscovery(discoveryAddress(*address))
	}
	for _, s := range panel.storages {
		if s.present {
			log.Printf("  %s (%s): %d runtime file(s)", s.label, s.runtime(), len(s.names))
		} else {
			log.Printf("  %s: not present", s.label)
		}
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go panel.serve(conn)
	}
}
