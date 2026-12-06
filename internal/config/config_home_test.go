package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoad_HomeDefaults(t *testing.T) {
	cfg, err := loadTOML(t, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Home.Note != "" {
		t.Fatalf("Home.Note = %q, want empty (feature off by default)", cfg.Home.Note)
	}
	if !reflect.DeepEqual(cfg.Home.HubProperties, DefaultHomeHubProperties) {
		t.Fatalf("Home.HubProperties = %v, want %v", cfg.Home.HubProperties, DefaultHomeHubProperties)
	}
	if !reflect.DeepEqual(cfg.Home.TriageExclude, DefaultHomeTriageExclude) {
		t.Fatalf("Home.TriageExclude = %v, want %v", cfg.Home.TriageExclude, DefaultHomeTriageExclude)
	}
}

func TestLoad_HomeNormalizes(t *testing.T) {
	cfg, err := loadTOML(t, "[home]\nnote = \" Maps\\\\Home/ \"\nhub_properties = [\" area \", \"area\", \"\"]\ntriage_exclude = [\"Old/\", \"Old\"]\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Home.Note != "Maps/Home.md" {
		t.Fatalf("Home.Note = %q, want Maps/Home.md", cfg.Home.Note)
	}
	if !reflect.DeepEqual(cfg.Home.HubProperties, []string{"area"}) {
		t.Fatalf("Home.HubProperties = %v", cfg.Home.HubProperties)
	}
	if !reflect.DeepEqual(cfg.Home.TriageExclude, []string{"Old"}) {
		t.Fatalf("Home.TriageExclude = %v", cfg.Home.TriageExclude)
	}
}

func TestLoad_HomeEmptyListsStayEmpty(t *testing.T) {
	cfg, err := loadTOML(t, "[home]\nhub_properties = []\ntriage_exclude = []\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertEmptyNonNil(t, map[string][]string{
		"Home.HubProperties": cfg.Home.HubProperties,
		"Home.TriageExclude": cfg.Home.TriageExclude,
	})
}

func TestLoad_HomeRejectsUnusableLocations(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{name: "templates dir", body: "[home]\nnote = \"Templates/Home.md\"\n", want: "home.note"},
		{name: "ignored path", body: "ignore = [\"Drafts\"]\n\n[home]\nnote = \"Drafts/Home.md\"\n", want: "home.note"},
		{name: "triage excluded", body: "[home]\nnote = \"Threads/Home.md\"\n", want: "home.triage_exclude"},
		{name: "absolute", body: "[home]\nnote = \"/etc/Home.md\"\n", want: "home.note"},
		{name: "escapes", body: "[home]\nnote = \"../Home.md\"\n", want: "home.note"},
		{name: "control character", body: "[home]\nnote = \"Ho\\u0007me.md\"\n", want: "control character"},
		{name: "escaping exclude", body: "[home]\ntriage_exclude = [\"../x\"]\n", want: "home.triage_exclude[0]"},
		{name: "absolute exclude", body: "[home]\ntriage_exclude = [\"/x\"]\n", want: "home.triage_exclude[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadTOML(t, tc.body)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want mention of %q", err, tc.want)
			}
		})
	}
}

func TestSettingValueOf_HomeKeysAreEditable(t *testing.T) {
	cfg, err := loadTOML(t, "[home]\nnote = \"Home.md\"\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	v, err := SettingValueOf(cfg, "home.note")
	if err != nil || v.Text != "Home.md" {
		t.Fatalf("home.note = %+v, %v", v, err)
	}
	for _, key := range []string{"home.hub_properties", "home.triage_exclude"} {
		if _, ok := SettingSpecFor(key); !ok {
			t.Fatalf("%s is not an editable setting", key)
		}
	}
}
