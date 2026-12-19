package i18n

import (
	"encoding/json"
	"sync"
	"testing"
)

func TestTranslateChineseSkipsCatalogueLoad(t *testing.T) {
	activeTable.Store(nil)
	t.Cleanup(func() { activeTable.Store(nil) })

	for _, lang := range []string{"", "zh-CN"} {
		if got := Translate(lang, "界面语言"); got != "界面语言" {
			t.Fatalf("Translate(%q, %q) = %q, want %q", lang, "界面语言", got, "界面语言")
		}
		if got := Translate(lang, "未收录文本"); got != "未收录文本" {
			t.Fatalf("Translate(%q, %q) = %q, want %q", lang, "未收录文本", got, "未收录文本")
		}
		if table := activeTable.Load(); table != nil {
			t.Fatalf("Translate(%q, ...) loaded language table %q, want nil", lang, table.language)
		}
	}
}

func TestTranslateLoadsOnlyActiveLanguage(t *testing.T) {
	activeTable.Store(nil)
	t.Cleanup(func() { activeTable.Store(nil) })

	var full map[string]map[string]string
	if err := json.Unmarshal(catalogue, &full); err != nil {
		t.Fatalf("unmarshal catalogue: %v", err)
	}

	gotEn := Translate("en", "界面语言")
	wantEn := full["界面语言"]["en"]
	if gotEn != wantEn {
		t.Fatalf("Translate(en, 界面语言) = %q, want %q", gotEn, wantEn)
	}
	table := activeTable.Load()
	if table == nil || table.language != "en" {
		t.Fatalf("activeTable = %v, want en", table)
	}
	if len(table.entries) == 0 {
		t.Fatal("expected non-empty en table")
	}

	gotJa := Translate("ja", "界面语言")
	wantJa := full["界面语言"]["ja"]
	if gotJa != wantJa {
		t.Fatalf("Translate(ja, 界面语言) = %q, want %q", gotJa, wantJa)
	}
	table = activeTable.Load()
	if table == nil || table.language != "ja" {
		t.Fatalf("activeTable after switch = %v, want ja", table)
	}

	if got := Translate("fr", "界面语言"); got != "界面语言" {
		t.Fatalf("Translate(fr, 界面语言) = %q, want source fallback", got)
	}
	table = activeTable.Load()
	if table == nil || table.language != "fr" || table.entries != nil {
		t.Fatalf("activeTable for unknown language = %+v, want nil entries", table)
	}

	if got := Translate("en", ""); got != "" {
		t.Fatalf("Translate(en, empty) = %q, want empty", got)
	}
	if got := Translate("en", "用户自定义内容-never-in-catalogue"); got != "用户自定义内容-never-in-catalogue" {
		t.Fatalf("Translate(en, unknown) = %q, want verbatim source", got)
	}
}

func TestTranslateMatchesFullCatalogue(t *testing.T) {
	t.Cleanup(func() { activeTable.Store(nil) })

	var full map[string]map[string]string
	if err := json.Unmarshal(catalogue, &full); err != nil {
		t.Fatalf("unmarshal catalogue: %v", err)
	}

	for _, lang := range []string{"de", "en", "ja", "pt-BR", "ru"} {
		for source, row := range full {
			want := row[lang]
			if want == "" {
				want = source
			}
			if got := Translate(lang, source); got != want {
				t.Fatalf("Translate(%q, %q) = %q, want %q", lang, source, got, want)
			}
		}
	}
}

func TestTranslateConcurrentLanguageSwitch(t *testing.T) {
	t.Cleanup(func() { activeTable.Store(nil) })

	var full map[string]map[string]string
	if err := json.Unmarshal(catalogue, &full); err != nil {
		t.Fatalf("unmarshal catalogue: %v", err)
	}

	langs := []string{"", "zh-CN", "en", "ja", "de", "pt-BR", "ru"}
	var wg sync.WaitGroup
	for _, lang := range langs {
		wg.Add(1)
		go func(code string) {
			defer wg.Done()
			want := "界面语言"
			if code != "" && code != "zh-CN" {
				want = full["界面语言"][code]
			}
			for range 20 {
				if got := Translate(code, "界面语言"); got != want {
					t.Errorf("Translate(%q, 界面语言) = %q, want %q", code, got, want)
					return
				}
			}
		}(lang)
	}
	wg.Wait()
}
