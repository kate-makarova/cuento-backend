package Services

import (
	"os"
	"reflect"
	"testing"
)

func TestParseFrontendLocaleFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		input   string
		want    map[string]string
		wantErr bool
	}{
		{"exported object", "export const TRANSLATIONS_RU = {\n  \"a.b\": \"Один\",\n  \"c\": \"Два\"\n};\n", map[string]string{"a.b": "Один", "c": "Два"}, false},
		{"trailing comma", "export const T = {\n  \"a\": \"x\",\n};", map[string]string{"a": "x"}, false},
		{"braces inside text", `export const T = { "a": "{name} said }" };`, map[string]string{"a": "{name} said }"}, false},
		{"empty object", "export const T = {};", map[string]string{}, false},
		{"empty file", "", nil, true},
		{"no object", "export const T = [];", nil, true},
		{"non-string value", `export const T = { "a": 1 };`, nil, true},
		{"unquoted key", `export const T = { a: "x" };`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseFrontendLocaleFile([]byte(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// The shipped files must stay parseable: the backend serves them to every forum.
func TestParseFrontendLocaleFile_ShippedFiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"en.ts", "ru.ts"} {
		content, err := os.ReadFile("../../locales/" + name)
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		got, err := ParseFrontendLocaleFile(content)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		if len(got) < 100 {
			t.Errorf("%s: only %d strings parsed", name, len(got))
		}
	}
}

func TestRenderFrontendLocaleFile_RoundTrip(t *testing.T) {
	t.Parallel()
	in := map[string]string{"b": "<b>Два</b> & \"кавычки\"", "a": "Один"}
	content, err := RenderFrontendLocaleFile("pt-BR.ts", in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	wantPrefix := "export const TRANSLATIONS_PT_BR = {\n  \"a\": \"Один\",\n"
	if got := string(content); len(got) < len(wantPrefix) || got[:len(wantPrefix)] != wantPrefix {
		t.Errorf("rendered file starts %q, want %q", got, wantPrefix)
	}
	out, err := ParseFrontendLocaleFile(content)
	if err != nil {
		t.Fatalf("parse rendered: %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Errorf("round trip = %v, want %v", out, in)
	}
}

func TestValidateBackendLocaleFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		fileName string
		content  string
		wantErr  bool
	}{
		{"flat messages", "de.json", `{"date.today": "Heute"}`, false},
		{"region tag", "pt-BR.json", `{"date.today": "Hoje"}`, false},
		{"invalid json", "de.json", `{"date.today": `, true},
		{"name is not a language", "german.json", `{"date.today": "Heute"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBackendLocaleFile(tt.fileName, []byte(tt.content))
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestNewRuntimeLocale(t *testing.T) {
	t.Parallel()
	tests := []struct {
		code string
		want runtimeLocale
	}{
		{"ru-RU", runtimeLocale{Code: "ru-RU", LangPrefixes: []string{"ru"}, AngularLocale: "ru"}},
		{"DE-de", runtimeLocale{Code: "DE-de", LangPrefixes: []string{"de"}, AngularLocale: "de"}},
		{"es", runtimeLocale{Code: "es", LangPrefixes: []string{"es"}, AngularLocale: "es"}},
		{"eo-XX", runtimeLocale{Code: "eo-XX", LangPrefixes: []string{"eo"}}},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			if got := newRuntimeLocale(tt.code); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
