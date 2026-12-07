package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// pv5kApplication holds the original runtime bytes for a future upload.
type pv5kApplication struct {
	name   string
	bundle []byte
	digest [sha256.Size]byte
}

func loadPV5KApplication(path string) (*pv5kApplication, error) {
	if !strings.EqualFold(filepath.Ext(path), ".vpdr") {
		return nil, fmt.Errorf("PanelView 5000 runtime fixture must have a .vpdr extension")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return receivePV5KApplication(filepath.Base(path), file)
}

// Validate the ZIP structure without extracting paths or rewriting the OEM bundle.
func receivePV5KApplication(name string, input io.Reader) (*pv5kApplication, error) {
	bundle, err := io.ReadAll(input)
	if err != nil {
		return nil, fmt.Errorf("read runtime bundle: %w", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil && err != zip.ErrInsecurePath {
		return nil, fmt.Errorf("read runtime bundle directory: %w", err)
	}
	markers := map[string]bool{
		"META-INF/MANIFEST.MF": false,
		"ViewProject.h2.db":    false,
	}
	for _, member := range archive.File {
		if seen, known := markers[member.Name]; known {
			if seen || member.UncompressedSize64 == 0 || member.FileInfo().IsDir() {
				return nil, fmt.Errorf("invalid runtime bundle entry %q", member.Name)
			}
			markers[member.Name] = true
		}
	}
	if !markers["META-INF/MANIFEST.MF"] || !markers["ViewProject.h2.db"] {
		return nil, fmt.Errorf("runtime bundle is missing its manifest or ViewProject database")
	}
	return &pv5kApplication{name: name, bundle: bundle, digest: sha256.Sum256(bundle)}, nil
}
