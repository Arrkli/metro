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

const (
	departMode = "depart"
	arriveMode = "arrive"
)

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
	Time               string
	TransferMinutes    int
	AdvanceMinutes     int
	Mode               string
}

type webPageData struct {
	Branches []branchOption
	Stations []stationOption
	Form     webForm
	Error    string
	Plan     *webRoute
}

type webRoute struct {
	Mode             string
	RequestedTime    string
	ArrivalDeadline  string
	StartDeparture   string
	TransferMinutes  int
	AdvanceMinutes   int
	EstimatedArrival string
	Stations         []string
	Legs             []scheduleLeg
	Transfers        []scheduleTransfer
	Visits           []scheduleVisit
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
			Time:            time.Now().Format("15:04"),
			TransferMinutes: 2,
			AdvanceMinutes:  0,
			Mode:            departMode,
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
	if value := r.FormValue("time"); value != "" {
		form.Time = value
	} else {
		return form, fmt.Errorf("укажите время поездки")
	}
	mode := r.FormValue("mode")
	if mode == "" {
		mode = departMode
	}
	if mode != departMode && mode != arriveMode {
		return form, fmt.Errorf("выберите режим поездки")
	}
	form.Mode = mode
	transferMinutes, err := strconv.Atoi(r.FormValue("transferMinutes"))
	if err != nil || transferMinutes < 0 || transferMinutes > 60 {
		return form, fmt.Errorf("время пересадки должно быть от 0 до 60 минут")
	}
	form.TransferMinutes = transferMinutes
	if value := r.FormValue("advanceMinutes"); value != "" {
		advanceMinutes, err := strconv.Atoi(value)
		if err != nil || advanceMinutes < 0 || advanceMinutes > 360 {
			return form, fmt.Errorf("время прибытия заранее должно быть от 0 до 360 минут")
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
	if form.TransferMinutes < 0 || form.TransferMinutes > 60 {
		return nil, fmt.Errorf("время пересадки должно быть от 0 до 60 минут")
	}
	if form.AdvanceMinutes < 0 || form.AdvanceMinutes > 360 {
		return nil, fmt.Errorf("время прибытия заранее должно быть от 0 до 360 минут")
	}
	if form.Mode != departMode && form.Mode != arriveMode {
		return nil, fmt.Errorf("выберите режим поездки")
	}
	startMinute, err := parseClock(form.Time)
	if err != nil {
		return nil, err
	}
	steps, err := planner.FindPath(start, destination)
	if err != nil {
		return nil, err
	}
	var path schedulePath
	arrivalDeadline := startMinute
	if form.Mode == arriveMode {
		arrivalDeadline -= form.AdvanceMinutes
		if arrivalDeadline < 0 {
			return nil, fmt.Errorf("с учётом запаса срок прибытия не может быть раньше полуночи")
		}
		path, err = planner.latestEstimatedTimetablePath(steps, arrivalDeadline, form.TransferMinutes)
	} else {
		path, err = planner.estimateTimetablePath(steps, startMinute, form.TransferMinutes)
	}
	if err != nil {
		return nil, err
	}
	return &webRoute{
		Mode:             form.Mode,
		RequestedTime:    formatMinute(startMinute),
		ArrivalDeadline:  formatMinute(arrivalDeadline),
		StartDeparture:   path.StartDeparture,
		TransferMinutes:  form.TransferMinutes,
		AdvanceMinutes:   form.AdvanceMinutes,
		EstimatedArrival: path.EstimatedArrival,
		Stations:         path.Stations,
		Legs:             path.Legs,
		Transfers:        path.Transfers,
		Visits:           path.Visits,
	}, nil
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
