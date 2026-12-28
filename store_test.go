package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/inter-island-cargo-booking-all-freight/internal/cargo"
)

func TestADamagedFileIsRefusedNotOpenedAsEmpty(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"":                      "is empty",
		"  \n":                  "is empty",
		`{"entries":[{"v":"iic`: "damaged or cut off",
		`{"permits":[]}`:        "holds no entries list",
	}
	for content, want := range cases {
		path := filepath.Join(dir, "data.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v; want %q", content, err, want)
		}
	}
}

func TestAMissingFileIsANewBookAndNothingIsWrittenUntilSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("opening created the file")
	}
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if _, err := s.Append(cargo.Entry{Kind: cargo.KindLine, On: "2026-12-20", Named: &cargo.Named{Name: "Line A"}}, now); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved file: %v %v", info, err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(l *cargo.Log) {
		if len(l.Entries) != 1 || !cargo.VerifyChain(l.Entries).OK {
			t.Fatalf("reopened: %+v", l.Entries)
		}
	})
}

func TestMemoryIsUnchangedWhenTheSaveFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "data.json")
	s, _ := OpenStore(path)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if _, err := s.Append(cargo.Entry{Kind: cargo.KindLine, On: "2026-12-20", Named: &cargo.Named{Name: "Line A"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "sub"), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(dir, "sub"), 0o700)
	if _, err := s.Append(cargo.Entry{Kind: cargo.KindLine, On: "2026-12-20", Named: &cargo.Named{Name: "Line B"}}, now); err == nil {
		t.Fatal("save into a read-only folder succeeded")
	}
	s.Read(func(l *cargo.Log) {
		if len(l.Entries) != 1 {
			t.Fatalf("memory changed although the file was not saved: %d entries", len(l.Entries))
		}
	})
}
