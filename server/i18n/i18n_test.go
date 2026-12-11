package i18n

import "testing"

func TestLanguagesMatch(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	languages := catalog.Languages()
	if len(languages) < 2 {
		t.Fatalf("want at least two languages, got %v", languages)
	}
	reference := catalog.messages[languages[0]]
	for _, lang := range languages[1:] {
		messages := catalog.messages[lang]
		for key := range reference {
			if _, ok := messages[key]; !ok {
				t.Errorf("%s misses %s", lang, key)
			}
		}
		for key := range messages {
			if _, ok := reference[key]; !ok {
				t.Errorf("%s has extra %s", lang, key)
			}
		}
	}
}

func TestText(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := catalog.Text("zh-cn", "app.error.blobs_missing", 3), "有 3 个 blob 不存在"; got != want {
		t.Errorf("zh-cn: got %q, want %q", got, want)
	}
	if got, want := catalog.Text("en-us", "app.error.blobs_missing", 2), "2 blobs are missing"; got != want {
		t.Errorf("en-us: got %q, want %q", got, want)
	}
	if got, want := catalog.Text("en-us", "app.error.missing_key"), "app.error.missing_key"; got != want {
		t.Errorf("unknown key: got %q, want %q", got, want)
	}
}
