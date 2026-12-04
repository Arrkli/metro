package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportScheduleData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	lines := []Line{{
		Title: "Линия",
		Stations: []Station{{
			Title:        "Станция A",
			PagePath:     "/a",
			TransferPath: []string{"/b"},
			Schedules: []Schedule{{
				Direction: "Станция B",
				Departures: []Departure{{
					Minute:    8*60 + 5,
					LastTrain: true,
				}},
			}},
		}},
	}}

	if err := exportScheduleData(path, lines); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []Line
	if err := json.Unmarshal(content, &decoded); err != nil {
		t.Fatalf("export is not valid JSON: %v", err)
	}
	if len(decoded) != 1 || decoded[0].Stations[0].Schedules[0].Departures[0] != (Departure{Minute: 485, LastTrain: true}) {
		t.Fatalf("exported schedule was not preserved: %+v", decoded)
	}
	for _, key := range []string{`"title"`, `"pagePath"`, `"transferPath"`, `"lastTrain"`} {
		if !strings.Contains(string(content), key) {
			t.Errorf("export does not contain JSON key %s", key)
		}
	}
}
