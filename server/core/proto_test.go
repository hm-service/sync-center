package core

import (
	"bytes"
	"crypto/ed25519"
	"testing"
)

func TestManifestMessageIsSortedAndDelimited(t *testing.T) {
	files := []File{
		{Path: "b.txt", SHA256: "bb", Size: 2, Mode: 0o644, MTime: 2},
		{Path: "a.txt", SHA256: "aa", Size: 1, Mode: 0o600, MTime: 1},
	}
	want := "sync-center/v2/manifest\x00notes\x00dev-a\x00123\x00" +
		"a.txt\x00aa\x001\x00384\x001\n" +
		"b.txt\x00bb\x002\x00420\x002\n"
	if got := string(ManifestMessage("notes", "dev-a", 123, files)); got != want {
		t.Fatalf("manifest message:\n got %q\nwant %q", got, want)
	}
	// 输入顺序不影响结果
	if !bytes.Equal(ManifestMessage("notes", "dev-a", 123, files), ManifestMessage("notes", "dev-a", 123, []File{files[1], files[0]})) {
		t.Fatal("manifest message must not depend on input order")
	}
	// namespace 与 deviceId 都必须影响签名
	if bytes.Equal(ManifestMessage("notes", "dev-a", 123, files), ManifestMessage("other", "dev-a", 123, files)) {
		t.Fatal("namespace must be part of the signed message")
	}
}

func TestBlobAndReadMessages(t *testing.T) {
	if got, want := string(BlobMessage("notes", "dev-a", 9, "deadbeef")), "sync-center/v2/blob\x00notes\x00dev-a\x009\x00deadbeef"; got != want {
		t.Fatalf("blob message: %q", got)
	}
	if got, want := string(ReadMessage("notes", "dev-a", 77, "GET", "/api/v2/notes/dev-a")), "sync-center/v2/read\x00notes\x00dev-a\x0077\x00GET\x00/api/v2/notes/dev-a"; got != want {
		t.Fatalf("read message: %q", got)
	}
}

func TestFingerprintAndNames(t *testing.T) {
	public := ed25519.PublicKey(bytes.Repeat([]byte{7}, ed25519.PublicKeySize))
	if got := Fingerprint(public); len(got) != 16 {
		t.Fatalf("fingerprint %q must be 16 hex characters", got)
	}
	for _, name := range []string{"notes", "device-a1b2", "A-1"} {
		if err := ValidName(name); err != nil {
			t.Errorf("%q should be a valid name: %v", name, err)
		}
	}
	for _, name := range []string{"", "a/b", "a b", "名字", string(make([]byte, 65))} {
		if err := ValidName(name); err == nil {
			t.Errorf("%q should be rejected", name)
		}
	}
}

func TestValidatePath(t *testing.T) {
	valid := []string{"a.txt", "notes/2026/todo.md", "x"}
	for _, path := range valid {
		if err := ValidatePath(path); err != nil {
			t.Errorf("%q should be valid: %v", path, err)
		}
	}
	invalid := []string{"", "/abs", "a//b", "a/./b", "a/../b", "a\\b", "a\x01b", "a/"}
	for _, path := range invalid {
		if err := ValidatePath(path); err == nil {
			t.Errorf("%q should be rejected", path)
		}
	}
}

func TestValidateFilesRejectsDuplicates(t *testing.T) {
	file := File{Path: "a", SHA256: "0f5f", Size: 0}
	if err := ValidateFiles([]File{file}); err == nil {
		t.Fatal("short digest should be rejected")
	}
	good := File{Path: "a", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	if err := ValidateFiles([]File{good, good}); err == nil {
		t.Fatal("duplicate paths should be rejected")
	}
}
