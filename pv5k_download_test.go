package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

func TestPV5KDownloadPublishesExactBytes(t *testing.T) {
	payload := []byte{0, 1, 2, 3, 255}
	dir := t.TempDir()
	download, err := beginPV5KDownload(dir, "application.vpd", int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	defer download.abort()
	if path, digest, err := download.appendBlock(payload[:2], true, false); err != nil || path != "" || digest != "" {
		t.Fatalf("early block: path %q, digest %q, err %v", path, digest, err)
	}
	path, digest, err := download.appendBlock(payload[2:], false, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) || digest != fmt.Sprintf("%x", sha256.Sum256(payload)) {
		t.Fatal("published bytes or digest differ from the download")
	}
}

func TestPV5KDownloadDiscardedOnIncompleteFinalBlock(t *testing.T) {
	dir := t.TempDir()
	download, err := beginPV5KDownload(dir, "application.vpd", 5)
	if err != nil {
		t.Fatal(err)
	}
	defer download.abort()
	if _, _, err := download.appendBlock([]byte{1, 2}, true, true); err == nil {
		t.Fatal("accepted a final block smaller than the announced download")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("incomplete transfer left files behind: %v", entries)
	}
}
