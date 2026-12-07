package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestReceivePV5KApplication(t *testing.T) {
	var bundle bytes.Buffer
	writer := zip.NewWriter(&bundle)
	for _, name := range []string{"META-INF/MANIFEST.MF", "ViewProject.h2.db"} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte("fixture")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	payload := bundle.Bytes()
	app, err := receivePV5KApplication("runtime.vpdr", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(app.bundle, payload) || app.digest != sha256.Sum256(payload) {
		t.Fatal("accepted runtime bytes or digest differ from the input")
	}
	if _, err := receivePV5KApplication("runtime.vpdr", bytes.NewReader(payload[:len(payload)/2])); err == nil {
		t.Fatal("accepted a truncated ZIP directory")
	}
}
