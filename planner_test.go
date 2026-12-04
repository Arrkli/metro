package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func parseTestHTML(source string) (*html.Node, error) {
	return html.Parse(strings.NewReader(source))
}

func TestFindRouteWithTransfer(t *testing.T) {
	planner := newPlanner([]Line{
		{
			Title: "Первая линия",
			Stations: []Station{
				{
					Title:     "Станція «A»",
					PagePath:  "/a",
					Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{{Minute: 8 * 60}}}},
				},
				{
					Title:        "Станція «B»",
					PagePath:     "/b",
					TransferPath: []string{"/c"},
				},
			},
		},
		{
			Title: "Вторая линия",
			Stations: []Station{
				{
					Title:     "Станція «C»",
					PagePath:  "/c",
					Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «D»", Departures: []Departure{{Minute: 8*60 + 10}}}},
				},
				{Title: "Станція «D»", PagePath: "/d"},
			},
		},
	})

	steps, err := planner.FindRoute(0, 3, 7*60+59)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("got %d route steps, want 3", len(steps))
	}
	if steps[0].StartMinute != 8*60 || steps[0].EndMinute != 8*60+2 {
		t.Fatalf("first ride = %02d:%02d-%02d:%02d, want 08:00-08:02",
			steps[0].StartMinute/60, steps[0].StartMinute%60,
			steps[0].EndMinute/60, steps[0].EndMinute%60)
	}
	if steps[1].Kind != transferStep || steps[1].EndMinute != 8*60+7 {
		t.Fatalf("transfer step = %+v, want arrival at 08:07", steps[1])
	}
	if steps[2].StartMinute != 8*60+10 || steps[2].EndMinute != 8*60+12 {
		t.Fatalf("second ride = %+v, want 08:10-08:12", steps[2])
	}
}

func TestFindRouteUsesNextDepartureWhenTimeMissed(t *testing.T) {
	planner := newPlanner([]Line{{
		Title: "Линия",
		Stations: []Station{
			{
				Title:     "Станція «A»",
				PagePath:  "/a",
				Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{{Minute: 8 * 60}, {Minute: 8*60 + 10}}}},
			},
			{Title: "Станція «B»", PagePath: "/b"},
		},
	}})

	steps, err := planner.FindRoute(0, 1, 8*60+1)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].StartMinute != 8*60+10 {
		t.Fatalf("got route steps %+v, want next departure at 08:10", steps)
	}
}

func TestFindLatestRouteMeetsDeadlineWithBuffer(t *testing.T) {
	planner := newPlanner([]Line{{
		Title: "Линия",
		Stations: []Station{
			{
				Title:     "Станція «A»",
				PagePath:  "/a",
				Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{{Minute: 8 * 60}}}},
			},
			{Title: "Станція «B»", PagePath: "/b"},
		},
	}})

	steps, latestStart, err := planner.FindLatestRoute(0, 1, 8*60+5)
	if err != nil {
		t.Fatal(err)
	}
	if latestStart != 8*60 || routeArrivalMinute(steps) != 8*60+2 {
		t.Fatalf("latest start=%s arrival=%s, want 08:00 and 08:02",
			formatMinute(latestStart), formatMinute(routeArrivalMinute(steps)))
	}
}

func TestParseTableReadsMinutesAndLastTrainMarker(t *testing.T) {
	doc, err := parseTestHTML(`<table><tbody><tr><td>5:</td><td>31</td><td>&nbsp;</td><td>50*</td></tr></tbody></table>`)
	if err != nil {
		t.Fatal(err)
	}
	table := findElement(doc, "table")
	departures := parseTable(table)
	if len(departures) != 2 {
		t.Fatalf("got %d departures, want 2", len(departures))
	}
	if departures[0].Minute != 5*60+31 || departures[0].LastTrain {
		t.Fatalf("first departure = %+v, want 05:31", departures[0])
	}
	if departures[1].Minute != 5*60+50 || !departures[1].LastTrain {
		t.Fatalf("second departure = %+v, want 05:50*", departures[1])
	}
}

func TestWebRouteFormRendersArrivalDeadlineAndBuffer(t *testing.T) {
	planner := newPlanner([]Line{{
		Title: "Линия",
		Stations: []Station{
			{
				Title:     "Станція «A»",
				PagePath:  "/a",
				Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{{Minute: 8 * 60}}}},
			},
			{Title: "Станція «B»", PagePath: "/b"},
		},
	}})
	handler, err := newWebHandler(planner)
	if err != nil {
		t.Fatal(err)
	}

	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, httptest.NewRequest(http.MethodGet, "/", nil))
	if getResponse.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", getResponse.Code)
	}
	if !strings.Contains(getResponse.Body.String(), `id="startBranch"`) ||
		!strings.Contains(getResponse.Body.String(), "Приехать к указанному времени") ||
		!strings.Contains(getResponse.Body.String(), `data-server-rendered="yes"`) {
		t.Fatalf("GET / did not render the route form:\n%s", getResponse.Body.String())
	}

	form := url.Values{
		"startBranch":        {"0"},
		"startStation":       {"0:0"},
		"destinationBranch":  {"0"},
		"destinationStation": {"0:1"},
		"mode":               {"arrive"},
		"time":               {"08:10"},
		"advanceMinutes":     {"5"},
	}
	postResponse := httptest.NewRecorder()
	postRequest := httptest.NewRequest(http.MethodPost, "/route", strings.NewReader(form.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handler.ServeHTTP(postResponse, postRequest)
	if postResponse.Code != http.StatusOK {
		t.Fatalf("POST /route status = %d, want 200:\n%s", postResponse.Code, postResponse.Body.String())
	}
	for _, expected := range []string{"не позже 08:05", "не позже 08:00", "Ожидаемое прибытие:", "08:02"} {
		if !strings.Contains(postResponse.Body.String(), expected) {
			t.Errorf("route response does not contain %q:\n%s", expected, postResponse.Body.String())
		}
	}
}

func TestPrintRouteShowsTransferAndEstimatedTimes(t *testing.T) {
	planner := newPlanner([]Line{
		{
			Title: "Первая линия",
			Stations: []Station{
				{
					Title:     "Станція «A»",
					PagePath:  "/a",
					Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{{Minute: 8 * 60}}}},
				},
				{Title: "Станція «B»", PagePath: "/b", TransferPath: []string{"/c"}},
			},
		},
		{
			Title: "Вторая линия",
			Stations: []Station{
				{Title: "Станція «C»", PagePath: "/c", Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «D»", Departures: []Departure{{Minute: 8*60 + 10}}}}},
				{Title: "Станція «D»", PagePath: "/d"},
			},
		},
	})
	steps, err := planner.FindRoute(0, 3, 7*60+59)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	planner.printRoute(&output, steps, 0, 3, 7*60+59, LeaveNoEarlierThan)
	for _, expected := range []string{
		"отправится в 08:00",
		"Станція «B»",
		"начало пересадки 08:02",
		"Станція «C»",
		"отправление поезда 08:10",
		"Пересадка: Станція «B» → Станція «C» (~5 мин, 08:02–08:07)",
		"Ожидаемое прибытие: ~08:12",
	} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("output does not contain %q:\n%s", expected, output.String())
		}
	}
}
