package main

import (
	"embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed web.html
var webFiles embed.FS

type branchOption struct {
	Index int
	Title string
}

type stationOption struct {
	Value     string
	LineIndex int
	Title     string
}

type webForm struct {
	StartBranch        int
	StartStation       string
	DestinationBranch  int
	DestinationStation string
	Mode               string
	Time               string
	AdvanceMinutes     int
}

type webPageData struct {
	Branches []branchOption
	Stations []stationOption
	Form     webForm
	Error    string
	Plan     *webRoute
}

type webRoute struct {
	Goal             string
	StartInstruction string
	ExpectedArrival  string
	MissedDeparture  string
	Stops            []webStop
	Transfers        []webTransfer
	LastTrainWarning bool
}

type webStop struct {
	Station   string
	Arrival   string
	Departure string
}

type webTransfer struct {
	From  string
	To    string
	Start string
	End   string
}

func startWebServer(lines []Line, address string) error {
	planner := newPlanner(lines)
	handler, err := newWebHandler(planner)
	if err != nil {
		return err
	}

	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	fmt.Printf("Веб-интерфейс запущен: http://%s\n", address)
	return server.ListenAndServe()
}

func newWebHandler(planner *Planner) (http.Handler, error) {
	pageTemplate, err := template.ParseFS(webFiles, "web.html")
	if err != nil {
		return nil, fmt.Errorf("загрузка веб-страницы: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "Метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		renderWebPage(pageTemplate, w, initialWebPageData(planner))
	})
	mux.HandleFunc("/route", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не поддерживается", http.StatusMethodNotAllowed)
			return
		}
		data := initialWebPageData(planner)
		if err := r.ParseForm(); err != nil {
			data.Error = "Не удалось прочитать форму: " + err.Error()
			renderWebPageStatus(pageTemplate, w, data, http.StatusBadRequest)
			return
		}
		form, err := submittedWebForm(r, data.Form)
		if err != nil {
			data.Error = err.Error()
			renderWebPageStatus(pageTemplate, w, data, http.StatusBadRequest)
			return
		}
		data.Form = form
		route, err := calculateWebRoute(planner, data.Form)
		status := http.StatusOK
		if err != nil {
			data.Error = err.Error()
			status = http.StatusBadRequest
		} else {
			data.Plan = route
		}
		renderWebPageStatus(pageTemplate, w, data, status)
	})
	return mux, nil
}

func initialWebPageData(planner *Planner) webPageData {
	data := webPageData{
		Form: webForm{
			Mode:           "depart",
			Time:           time.Now().Format("15:04"),
			AdvanceMinutes: 0,
		},
	}
	for lineIndex, line := range planner.Lines {
		data.Branches = append(data.Branches, branchOption{Index: lineIndex, Title: line.Title})
		for stationIndex, station := range line.Stations {
			data.Stations = append(data.Stations, stationOption{
				Value:     stationValue(lineIndex, stationIndex),
				LineIndex: lineIndex,
				Title:     station.Title,
			})
		}
	}
	if len(planner.Lines) > 0 && len(planner.Lines[0].Stations) > 0 {
		data.Form.StartStation = stationValue(0, 0)
		data.Form.DestinationStation = stationValue(0, 0)
		if len(planner.Lines[0].Stations) > 1 {
			data.Form.DestinationStation = stationValue(0, 1)
		}
	}
	return data
}

func stationValue(lineIndex, stationIndex int) string {
	return fmt.Sprintf("%d:%d", lineIndex, stationIndex)
}

func submittedWebForm(r *http.Request, defaults webForm) (webForm, error) {
	form := defaults
	startBranch, err := strconv.Atoi(r.FormValue("startBranch"))
	if err != nil {
		return form, fmt.Errorf("неверно выбрана ветка отправления")
	}
	form.StartBranch = startBranch
	destinationBranch, err := strconv.Atoi(r.FormValue("destinationBranch"))
	if err != nil {
		return form, fmt.Errorf("неверно выбрана ветка назначения")
	}
	form.DestinationBranch = destinationBranch
	if value := r.FormValue("startStation"); value != "" {
		form.StartStation = value
	} else {
		return form, fmt.Errorf("выберите станцию отправления")
	}
	if value := r.FormValue("destinationStation"); value != "" {
		form.DestinationStation = value
	} else {
		return form, fmt.Errorf("выберите станцию назначения")
	}
	if value := r.FormValue("mode"); value != "" {
		form.Mode = value
	} else {
		return form, fmt.Errorf("выберите режим поездки")
	}
	if value := r.FormValue("time"); value != "" {
		form.Time = value
	} else {
		return form, fmt.Errorf("укажите время поездки")
	}
	if value := r.FormValue("advanceMinutes"); value != "" {
		advanceMinutes, err := strconv.Atoi(value)
		if err != nil {
			return form, fmt.Errorf("запас времени должен быть целым числом минут")
		}
		form.AdvanceMinutes = advanceMinutes
	}
	return form, nil
}

func calculateWebRoute(planner *Planner, form webForm) (*webRoute, error) {
	start, err := selectedNode(planner, form.StartBranch, form.StartStation)
	if err != nil {
		return nil, fmt.Errorf("станция отправления: %w", err)
	}
	destination, err := selectedNode(planner, form.DestinationBranch, form.DestinationStation)
	if err != nil {
		return nil, fmt.Errorf("станция назначения: %w", err)
	}
	if start == destination {
		return nil, fmt.Errorf("выберите разные станции отправления и назначения")
	}
	startMinute, err := parseClock(form.Time)
	if err != nil {
		return nil, err
	}

	switch form.Mode {
	case "depart":
		steps, err := planner.FindRoute(start, destination, startMinute)
		if err != nil {
			return nil, err
		}
		return planner.makeWebRoute(steps, start, startMinute, LeaveNoEarlierThan, 0, 0), nil
	case "arrive":
		if form.AdvanceMinutes < 0 || form.AdvanceMinutes > 360 {
			return nil, fmt.Errorf("запас времени должен быть от 0 до 360 минут")
		}
		deadline := startMinute - form.AdvanceMinutes
		steps, latestStart, err := planner.FindLatestRoute(start, destination, deadline)
		if err != nil {
			return nil, err
		}
		return planner.makeWebRoute(steps, start, latestStart, ArriveAtStation, startMinute, form.AdvanceMinutes), nil
	default:
		return nil, fmt.Errorf("выберите режим прибытия или отправления")
	}
}

func selectedNode(planner *Planner, lineIndex int, value string) (int, error) {
	if lineIndex < 0 || lineIndex >= len(planner.Lines) {
		return 0, fmt.Errorf("неверно выбрана ветка")
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("выберите станцию из списка")
	}
	stationLine, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, fmt.Errorf("неверно выбрана ветка станции")
	}
	stationIndex, err := strconv.Atoi(parts[1])
	if err != nil || stationLine != lineIndex || stationIndex < 0 || stationIndex >= len(planner.Lines[lineIndex].Stations) {
		return 0, fmt.Errorf("станция не относится к выбранной ветке")
	}
	return nodeFor(planner, lineIndex, stationIndex), nil
}

func (p *Planner) makeWebRoute(
	steps []JourneyStep,
	start int,
	startMinute int,
	mode TravelMode,
	targetMinute int,
	advanceMinutes int,
) *webRoute {
	visits, hasLastTrain := p.buildVisits(steps, start, startMinute, mode)
	result := &webRoute{LastTrainWarning: hasLastTrain}
	if mode == ArriveAtStation {
		deadline := targetMinute - advanceMinutes
		result.Goal = fmt.Sprintf("Прибытие к %s с запасом %d мин: маршрут должен закончиться не позже %s.",
			formatMinute(targetMinute), advanceMinutes, formatMinute(deadline))
		result.StartInstruction = fmt.Sprintf("Будьте на начальной станции не позже %s.", formatMinute(startMinute))
	} else {
		result.Goal = fmt.Sprintf("Ищем маршрут с отправлением не раньше %s.", formatMinute(startMinute))
	}
	result.ExpectedArrival = formatMinute(routeArrivalMinute(steps))

	for _, visit := range visits {
		location := p.Locations[visit.Node]
		station := p.Lines[location.LineIndex].Stations[location.StationIndex]
		stop := webStop{Station: station.Title}
		if visit.HasArrival {
			stop.Arrival = formatWithEstimate(visit.Arrival, visit.ArrivalEstimated)
		}
		if visit.HasDeparture {
			switch {
			case visit.DepartureByWalk:
				stop.Departure = "Начало пересадки " + formatMinute(visit.Departure)
			case visit.DepartureEstimate:
				stop.Departure = "~" + formatMinute(visit.Departure) + " (оценка)"
			default:
				stop.Departure = formatDeparture(visit.Train)
				if visit.HasArrival && visit.Departure > visit.Arrival {
					stop.Departure += fmt.Sprintf(" (ожидание %d мин)", visit.Departure-visit.Arrival)
				}
			}
		}
		result.Stops = append(result.Stops, stop)
	}
	for _, step := range steps {
		if step.Kind == transferStep {
			result.Transfers = append(result.Transfers, webTransfer{
				From:  p.stationTitle(step.From),
				To:    p.stationTitle(step.To),
				Start: formatMinute(step.StartMinute),
				End:   formatMinute(step.EndMinute),
			})
		}
	}
	if mode == LeaveNoEarlierThan && len(steps) > 0 && steps[0].Kind == rideStep &&
		steps[0].From == start && steps[0].StartMinute > startMinute {
		result.MissedDeparture = "На заданное время поезда нет; ближайший подходящий отправляется в " +
			formatDeparture(steps[0].Train) + "."
	}
	return result
}

func formatWithEstimate(minute int, estimated bool) string {
	prefix := ""
	if estimated {
		prefix = "~"
	}
	return prefix + formatMinute(minute)
}

func renderWebPage(pageTemplate *template.Template, w http.ResponseWriter, data webPageData) {
	renderWebPageStatus(pageTemplate, w, data, http.StatusOK)
}

func renderWebPageStatus(pageTemplate *template.Template, w http.ResponseWriter, data webPageData, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	if err := pageTemplate.ExecuteTemplate(w, "web.html", data); err != nil {
		log.Printf("render web page: %v", err)
		http.Error(w, "Не удалось отобразить страницу", http.StatusInternalServerError)
	}
}
