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

func timetableTestPlanner() *Planner {
	return newPlanner([]Line{
		{
			Title: "Первая линия",
			Stations: []Station{
				{
					Title:    "Станція «A»",
					PagePath: "/a",
					Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «B»", Departures: []Departure{
						{Minute: 8 * 60},
						{Minute: 8*60 + 10, LastTrain: true},
					}}},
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
					Title:    "Станція «C»",
					PagePath: "/c",
					Schedules: []Schedule{{Direction: "В НАПРЯМКУ СТАНЦІЇ «D»", Departures: []Departure{
						{Minute: 8*60 + 10},
						{Minute: 8*60 + 20},
					}}},
				},
				{Title: "Станція «D»", PagePath: "/d"},
			},
		},
	})
}

func TestFindPathIncludesTransfersAndBuildsTimetableLegs(t *testing.T) {
	planner := timetableTestPlanner()
	steps, err := planner.FindPath(0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("got %d path steps, want 3", len(steps))
	}
	if steps[1].Kind != transferStep {
		t.Fatalf("middle path step = %+v, want a transfer", steps[1])
	}

	path, err := planner.buildTimetablePath(steps, 7*60+59)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(path.Stations, " → ") != "Станція «A» → Станція «B» → Станція «C» → Станція «D»" {
		t.Fatalf("path stations = %v", path.Stations)
	}
	if len(path.Legs) != 2 || len(path.Transfers) != 1 {
		t.Fatalf("built timetable path = %+v", path)
	}
	if strings.Join(path.Legs[0].Departures, ", ") != "08:00, 08:10*" ||
		strings.Join(path.Legs[1].Departures, ", ") != "08:10, 08:20" {
		t.Fatalf("departure times do not match the schedules: %+v", path.Legs)
	}
	if path.Transfers[0] != (scheduleTransfer{From: "Станція «B»", To: "Станція «C»"}) {
		t.Fatalf("transfer = %+v", path.Transfers[0])
	}
}

func TestFindPathPrefersFewerTransfersOverShorterPath(t *testing.T) {
	planner := newPlanner([]Line{
		{
			Title: "Прямая линия",
			Stations: []Station{
				{Title: "A", PagePath: "/a", TransferPath: []string{"/a-shortcut"}},
				{Title: "M", PagePath: "/m"},
				{Title: "D", PagePath: "/d", TransferPath: []string{"/d-shortcut"}},
			},
		},
		{
			Title: "Линия с пересадками",
			Stations: []Station{
				{Title: "A2", PagePath: "/a-shortcut"},
				{Title: "D2", PagePath: "/d-shortcut"},
			},
		},
	})

	steps, err := planner.FindPath(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].Kind != rideStep || steps[1].Kind != rideStep {
		t.Fatalf("path = %+v, want direct two-station ride without transfers", steps)
	}
}

func TestEstimatedTimetablePathUsesTransferTimeAndFindsLatestDeparture(t *testing.T) {
	planner := timetableTestPlanner()
	steps, err := planner.FindPath(0, 3)
	if err != nil {
		t.Fatal(err)
	}

	departing, err := planner.estimateTimetablePath(steps, 7*60+59, 10)
	if err != nil {
		t.Fatal(err)
	}
	if departing.StartDeparture != "08:00" || departing.Legs[0].EstimatedArrival != "08:02:30" ||
		departing.Legs[1].PlannedDeparture != "08:20" || departing.EstimatedArrival != "08:22:30" {
		t.Fatalf("departure estimate = %+v, want 08:00 → 08:02:30, transfer 10m, 08:20 → 08:22:30", departing)
	}
	if len(departing.Visits) != 5 {
		t.Fatalf("route timeline has %d events, want 5: %+v", len(departing.Visits), departing.Visits)
	}
	for index, expected := range []scheduleVisit{
		{Station: "Станція «A»", Time: "08:00", Event: "Отправление по расписанию"},
		{Station: "Станція «B»", Time: "~08:02:30", Event: "Прибытие, +2,5 мин (оценка)"},
		{Station: "Станція «C»", Time: "~08:12:30", Event: "Пересадка, +10 мин (оценка)"},
		{Station: "Станція «C»", Time: "08:20", Event: "Отправление по расписанию"},
		{Station: "Станція «D»", Time: "~08:22:30", Event: "Прибытие, +2,5 мин (оценка)"},
	} {
		if departing.Visits[index] != expected {
			t.Errorf("timeline event %d = %+v, want %+v", index, departing.Visits[index], expected)
		}
	}

	arriving, err := planner.latestEstimatedTimetablePath(steps, 8*60+23, 0)
	if err != nil {
		t.Fatal(err)
	}
	if arriving.StartDeparture != "08:10*" || arriving.EstimatedArrival != "08:22:30" {
		t.Fatalf("arrival estimate = %+v, want latest departure 08:10* and arrival 08:22:30", arriving)
	}
	if _, err := planner.latestEstimatedTimetablePath(steps, 8*60+12, 0); err == nil {
		t.Fatal("latestEstimatedTimetablePath found a route before the earliest estimated arrival")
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

func TestCleanDisplayTitleRemovesWeekendSuffix(t *testing.T) {
	for _, test := range []struct {
		title string
		want  string
	}{
		{"Холодногірсько-заводська лінія (вихідні дні)", "Холодногірсько-заводська лінія"},
		{"Станція «Холодна гора» (вихідні)", "Станція «Холодна гора»"},
		{"Станція без приписки", "Станція без приписки"},
	} {
		if got := cleanDisplayTitle(test.title); got != test.want {
			t.Errorf("cleanDisplayTitle(%q) = %q, want %q", test.title, got, test.want)
		}
	}
}

func TestWebRouteSupportsDepartAndArriveModes(t *testing.T) {
	handler, err := newWebHandler(timetableTestPlanner())
	if err != nil {
		t.Fatal(err)
	}

	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, httptest.NewRequest(http.MethodGet, "/", nil))
	if getResponse.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", getResponse.Code)
	}
	if !strings.Contains(getResponse.Body.String(), `id="time" name="time" type="time"`) ||
		!strings.Contains(getResponse.Body.String(), `id="setCurrentTime"`) ||
		!strings.Contains(getResponse.Body.String(), `id="transferMinutes" name="transferMinutes" type="number" min="0" max="60" value="2"`) ||
		!strings.Contains(getResponse.Body.String(), `id="advanceMinutes" name="advanceMinutes" type="number" min="0" max="360" value="0"`) ||
		!strings.Contains(getResponse.Body.String(), `name="mode" value="depart" checked`) ||
		!strings.Contains(getResponse.Body.String(), `name="mode" value="arrive"`) {
		t.Fatalf("GET / did not render the trip mode and time inputs:\n%s", getResponse.Body.String())
	}

	submit := func(mode, time, transferMinutes, advanceMinutes string) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{
			"startBranch":        {"0"},
			"startStation":       {"0:0"},
			"destinationBranch":  {"1"},
			"destinationStation": {"1:1"},
			"mode":               {mode},
			"time":               {time},
			"transferMinutes":    {transferMinutes},
			"advanceMinutes":     {advanceMinutes},
		}
		request := httptest.NewRequest(http.MethodPost, "/route", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	departResponse := submit(departMode, "07:59", "10", "0")
	if departResponse.Code != http.StatusOK {
		t.Fatalf("depart POST status = %d, want 200:\n%s", departResponse.Code, departResponse.Body.String())
	}
	departBody := html.UnescapeString(departResponse.Body.String())
	for _, expected := range []string{"Искать отправление не раньше 07:59", "Полный маршрут по времени", "~08:02:30", "Пересадка, +10 мин (оценка)", "Отправление по расписанию: 08:00", "Ориентировочное прибытие: ~08:02:30", "Отправление по расписанию: 08:20", "Ориентировочное прибытие: ~08:22:30"} {
		if !strings.Contains(departBody, expected) {
			t.Errorf("depart response does not contain %q:\n%s", expected, departBody)
		}
	}

	arriveResponse := submit(arriveMode, "08:23", "0", "10")
	if arriveResponse.Code != http.StatusOK {
		t.Fatalf("arrive POST status = %d, want 200:\n%s", arriveResponse.Code, arriveResponse.Body.String())
	}
	for _, expected := range []string{"прибыть не позже 08:23 (запас 10 мин; расчётный крайний срок 08:13)", "Последнее подходящее отправление: 08:00", "Ориентировочное прибытие: ~08:12:30"} {
		if !strings.Contains(arriveResponse.Body.String(), expected) {
			t.Errorf("arrive response does not contain %q:\n%s", expected, arriveResponse.Body.String())
		}
	}
}

func TestSubmittedWebFormValidatesArrivalBufferMinutes(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{value: "0", valid: true},
		{value: "360", valid: true},
		{value: "-1"},
		{value: "361"},
		{value: "five"},
	} {
		form := url.Values{
			"startBranch":        {"0"},
			"startStation":       {"0:0"},
			"destinationBranch":  {"0"},
			"destinationStation": {"0:1"},
			"time":               {"08:00"},
			"transferMinutes":    {"2"},
			"advanceMinutes":     {test.value},
		}
		request := httptest.NewRequest(http.MethodPost, "/route", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if err := request.ParseForm(); err != nil {
			t.Fatal(err)
		}
		_, err := submittedWebForm(request, webForm{})
		if test.valid && err != nil {
			t.Errorf("advanceMinutes=%q rejected: %v", test.value, err)
		}
		if !test.valid && err == nil {
			t.Errorf("advanceMinutes=%q accepted, want validation error", test.value)
		}
	}
}

func TestSubmittedWebFormValidatesTransferMinutes(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{value: "0", valid: true},
		{value: "60", valid: true},
		{value: "-1"},
		{value: "61"},
		{value: "five"},
		{value: ""},
	} {
		form := url.Values{
			"startBranch":        {"0"},
			"startStation":       {"0:0"},
			"destinationBranch":  {"0"},
			"destinationStation": {"0:1"},
			"time":               {"08:00"},
			"transferMinutes":    {test.value},
		}
		request := httptest.NewRequest(http.MethodPost, "/route", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if err := request.ParseForm(); err != nil {
			t.Fatal(err)
		}
		_, err := submittedWebForm(request, webForm{})
		if test.valid && err != nil {
			t.Errorf("transferMinutes=%q rejected: %v", test.value, err)
		}
		if !test.valid && err == nil {
			t.Errorf("transferMinutes=%q accepted, want validation error", test.value)
		}
	}
}

func TestPrintTimetablePathDoesNotEstimateTravelTimes(t *testing.T) {
	planner := timetableTestPlanner()
	steps, err := planner.FindPath(0, 3)
	if err != nil {
		t.Fatal(err)
	}
	path, err := planner.buildTimetablePath(steps, 7*60+59)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	planner.printTimetablePath(&output, path)
	for _, expected := range []string{"08:00, 08:10*", "08:10, 08:20", "Время прибытия и успеваемость пересадок не рассчитываются"} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("CLI output does not contain %q:\n%s", expected, output.String())
		}
	}
	for _, forbidden := range []string{"Ожидаемое прибытие", "08:02", "08:07", "08:12"} {
		if strings.Contains(output.String(), forbidden) {
			t.Errorf("CLI output contains estimated time %q:\n%s", forbidden, output.String())
		}
	}
}
