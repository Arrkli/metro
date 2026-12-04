package main

import (
	"bufio"
	"container/heap"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	minutesBetweenStations = 2
	minutesForTransfer     = 5
)

type Departure struct {
	Minute    int  `json:"minute"`
	LastTrain bool `json:"lastTrain"`
}

type Schedule struct {
	Direction  string      `json:"direction"`
	Departures []Departure `json:"departures"`
}

type Station struct {
	Title        string     `json:"title"`
	PagePath     string     `json:"pagePath"`
	Schedules    []Schedule `json:"schedules"`
	TransferPath []string   `json:"transferPath"`
}

type Line struct {
	Title    string    `json:"title"`
	Stations []Station `json:"stations"`
}

type TravelMode int

const (
	ArriveAtStation TravelMode = iota + 1
	LeaveNoEarlierThan
)

type Location struct {
	LineIndex    int
	StationIndex int
}

type JourneyStep struct {
	Kind        stepKind
	From        int
	To          int
	LineIndex   int
	FromIndex   int
	ToIndex     int
	Direction   int
	StartMinute int
	EndMinute   int
	Train       Departure
}

type stepKind int

const (
	rideStep stepKind = iota + 1
	transferStep
)

type rideOption struct {
	To        int
	LineIndex int
	FromIndex int
	ToIndex   int
	Direction int
	Schedule  Schedule
}

type Planner struct {
	Lines     []Line
	Locations []Location
	Transfers map[int][]int
}

type stationVisit struct {
	Node              int
	Arrival           int
	HasArrival        bool
	ArrivalEstimated  bool
	Departure         int
	HasDeparture      bool
	DepartureEstimate bool
	DepartureByWalk   bool
	Train             Departure
}

type queueItem struct {
	Node int
	Time int
}

type priorityQueue []*queueItem

func (q priorityQueue) Len() int           { return len(q) }
func (q priorityQueue) Less(i, j int) bool { return q[i].Time < q[j].Time }
func (q priorityQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *priorityQueue) Push(value any) {
	item := value.(*queueItem)
	*q = append(*q, item)
}
func (q *priorityQueue) Pop() any {
	old := *q
	item := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	return item
}

func runPlanner(lines []Line, input io.Reader, output io.Writer) error {
	planner := newPlanner(lines)
	if len(planner.Locations) == 0 {
		return fmt.Errorf("нет станций для построения маршрута")
	}

	scanner := bufio.NewScanner(input)
	fmt.Fprintln(output, "\nВыберите станцию отправления и назначения:")
	for node, location := range planner.Locations {
		station := lines[location.LineIndex].Stations[location.StationIndex]
		fmt.Fprintf(output, "%2d) %s — %s\n", node+1, lines[location.LineIndex].Title, station.Title)
	}

	start, err := readChoice(scanner, output, "Номер станции отправления: ", len(planner.Locations))
	if err != nil {
		return err
	}
	destination, err := readChoice(scanner, output, "Номер станции назначения: ", len(planner.Locations))
	if err != nil {
		return err
	}
	start--
	destination--
	if start == destination {
		return fmt.Errorf("станции отправления и назначения совпадают")
	}

	mode, err := readChoice(scanner, output,
		"Время задаётся как 1 — прибытие на начальную станцию, 2 — желаемое время отправления: ", 2)
	if err != nil {
		return err
	}
	startMinute, err := readClock(scanner, output, "Введите время в формате ЧЧ:ММ: ")
	if err != nil {
		return err
	}

	steps, err := planner.FindRoute(start, destination, startMinute)
	if err != nil {
		return err
	}
	modeValue := TravelMode(mode)
	planner.printRoute(output, steps, start, destination, startMinute, modeValue)
	return nil
}

func newPlanner(lines []Line) *Planner {
	planner := &Planner{
		Lines:     lines,
		Transfers: make(map[int][]int),
	}
	pathToNode := make(map[string]int)
	for lineIndex, line := range lines {
		for stationIndex, station := range line.Stations {
			node := len(planner.Locations)
			planner.Locations = append(planner.Locations, Location{
				LineIndex:    lineIndex,
				StationIndex: stationIndex,
			})
			pathToNode[normalizePath(station.PagePath)] = node
		}
	}

	for lineIndex, line := range lines {
		for stationIndex, station := range line.Stations {
			from := nodeFor(planner, lineIndex, stationIndex)
			for _, transferPath := range station.TransferPath {
				to, ok := pathToNode[normalizePath(transferPath)]
				if !ok || from == to {
					continue
				}
				planner.Transfers[from] = appendUnique(planner.Transfers[from], to)
				planner.Transfers[to] = appendUnique(planner.Transfers[to], from)
			}
		}
	}
	return planner
}

func (p *Planner) FindRoute(start, destination, startMinute int) ([]JourneyStep, error) {
	if start < 0 || start >= len(p.Locations) || destination < 0 || destination >= len(p.Locations) {
		return nil, fmt.Errorf("номер станции вне диапазона")
	}
	if start == destination {
		return nil, fmt.Errorf("станции отправления и назначения совпадают")
	}

	distances := make([]int, len(p.Locations))
	visited := make([]bool, len(p.Locations))
	previous := make([]JourneyStep, len(p.Locations))
	hasPrevious := make([]bool, len(p.Locations))
	for node := range distances {
		distances[node] = int(^uint(0) >> 1)
	}
	distances[start] = startMinute

	queue := priorityQueue{&queueItem{Node: start, Time: startMinute}}
	heap.Init(&queue)
	for queue.Len() > 0 {
		current := heap.Pop(&queue).(*queueItem)
		if visited[current.Node] || current.Time != distances[current.Node] {
			continue
		}
		if current.Node == destination {
			break
		}
		visited[current.Node] = true

		for _, next := range p.Transfers[current.Node] {
			arrival := current.Time + minutesForTransfer
			p.relax(next, JourneyStep{
				Kind:        transferStep,
				From:        current.Node,
				To:          next,
				StartMinute: current.Time,
				EndMinute:   arrival,
			}, arrival, distances, previous, hasPrevious, &queue)
		}

		for _, option := range p.rideOptions(current.Node) {
			departure, ok := nextDeparture(option.Schedule.Departures, current.Time)
			if !ok {
				continue
			}
			travelMinutes := abs(option.ToIndex-option.FromIndex) * minutesBetweenStations
			arrival := departure.Minute + travelMinutes
			p.relax(option.To, JourneyStep{
				Kind:        rideStep,
				From:        current.Node,
				To:          option.To,
				LineIndex:   option.LineIndex,
				FromIndex:   option.FromIndex,
				ToIndex:     option.ToIndex,
				Direction:   option.Direction,
				StartMinute: departure.Minute,
				EndMinute:   arrival,
				Train:       departure,
			}, arrival, distances, previous, hasPrevious, &queue)
		}
	}

	if distances[destination] == int(^uint(0)>>1) {
		return nil, fmt.Errorf("не удалось найти маршрут с отправлением не раньше %s; возможно, поезда на сегодня уже не ходят",
			formatMinute(startMinute))
	}

	var steps []JourneyStep
	for node := destination; node != start; {
		if !hasPrevious[node] {
			return nil, fmt.Errorf("не удалось восстановить найденный маршрут")
		}
		step := previous[node]
		steps = append(steps, step)
		node = step.From
	}
	for left, right := 0, len(steps)-1; left < right; left, right = left+1, right-1 {
		steps[left], steps[right] = steps[right], steps[left]
	}
	return steps, nil
}

func (p *Planner) FindLatestRoute(start, destination, deadline int) ([]JourneyStep, int, error) {
	if deadline < 0 {
		return nil, 0, fmt.Errorf("время прибытия с указанным запасом оказалось раньше полуночи")
	}
	bestSteps, err := p.FindRoute(start, destination, 0)
	if err != nil {
		return nil, 0, err
	}
	if routeArrivalMinute(bestSteps) > deadline {
		return nil, 0, fmt.Errorf("даже самый ранний маршрут прибывает позже %s", formatMinute(deadline))
	}

	bestStart := 0
	low, high := 0, deadline
	for low <= high {
		middle := low + (high-low)/2
		steps, err := p.FindRoute(start, destination, middle)
		if err == nil && routeArrivalMinute(steps) <= deadline {
			bestStart = middle
			bestSteps = steps
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	return bestSteps, bestStart, nil
}

func routeArrivalMinute(steps []JourneyStep) int {
	if len(steps) == 0 {
		return 0
	}
	return steps[len(steps)-1].EndMinute
}

func (p *Planner) relax(
	next int,
	step JourneyStep,
	arrival int,
	distances []int,
	previous []JourneyStep,
	hasPrevious []bool,
	queue *priorityQueue,
) {
	if arrival >= distances[next] {
		return
	}
	distances[next] = arrival
	previous[next] = step
	hasPrevious[next] = true
	heap.Push(queue, &queueItem{Node: next, Time: arrival})
}

func (p *Planner) rideOptions(node int) []rideOption {
	location := p.Locations[node]
	line := p.Lines[location.LineIndex]
	station := line.Stations[location.StationIndex]
	var options []rideOption

	for _, schedule := range station.Schedules {
		direction := lineDirection(line, location.StationIndex, schedule.Direction)
		if direction == 0 {
			continue
		}
		for target := location.StationIndex + direction; target >= 0 && target < len(line.Stations); target += direction {
			options = append(options, rideOption{
				To:        nodeFor(p, location.LineIndex, target),
				LineIndex: location.LineIndex,
				FromIndex: location.StationIndex,
				ToIndex:   target,
				Direction: direction,
				Schedule:  schedule,
			})
		}
	}
	return options
}

func (p *Planner) printRoute(
	output io.Writer,
	steps []JourneyStep,
	start int,
	destination int,
	startMinute int,
	mode TravelMode,
) {
	if mode == ArriveAtStation {
		fmt.Fprintf(output, "\nВы будете на начальной станции к %s.\n", formatMinute(startMinute))
	} else {
		fmt.Fprintf(output, "\nИщем отправление не раньше %s.\n", formatMinute(startMinute))
	}
	fmt.Fprintf(output, "Расчётное время: %d мин между соседними станциями, %d мин на пересадку; стоянки поездов не учитываются.\n",
		minutesBetweenStations, minutesForTransfer)

	visits, hasLastTrain := p.buildVisits(steps, start, startMinute, mode)

	if len(steps) > 0 && steps[0].Kind == rideStep && steps[0].From == start &&
		steps[0].StartMinute > startMinute {
		if mode == ArriveAtStation {
			fmt.Fprintf(output, "После вашего прибытия ближайший поезд по маршруту отправится в %s.\n",
				formatDeparture(steps[0].Train))
		} else {
			fmt.Fprintf(output, "В заданное время поезд не отправляется; ближайший по маршруту отправится в %s.\n",
				formatDeparture(steps[0].Train))
		}
	}

	fmt.Fprintln(output, "\nМаршрут:")
	for _, visit := range visits {
		location := p.Locations[visit.Node]
		station := p.Lines[location.LineIndex].Stations[location.StationIndex]
		fmt.Fprintf(output, "%s — ", station.Title)
		if visit.HasArrival {
			if visit.ArrivalEstimated {
				fmt.Fprintf(output, "прибытие ~%s", formatMinute(visit.Arrival))
			} else {
				fmt.Fprintf(output, "прибытие %s", formatMinute(visit.Arrival))
			}
		}
		if visit.HasDeparture {
			if visit.HasArrival {
				fmt.Fprint(output, "; ")
			}
			switch {
			case visit.DepartureByWalk:
				fmt.Fprintf(output, "начало пересадки %s", formatMinute(visit.Departure))
			case visit.DepartureEstimate:
				fmt.Fprintf(output, "отправление ~%s (оценка)", formatMinute(visit.Departure))
			default:
				fmt.Fprintf(output, "отправление поезда %s", formatDeparture(visit.Train))
				if visit.HasArrival && visit.Departure > visit.Arrival {
					fmt.Fprintf(output, " (ожидание %d мин)", visit.Departure-visit.Arrival)
				}
			}
		}
		fmt.Fprintln(output)
	}
	for _, step := range steps {
		if step.Kind == transferStep {
			fmt.Fprintf(output, "Пересадка: %s → %s (~%d мин, %s–%s).\n",
				p.stationTitle(step.From), p.stationTitle(step.To), minutesForTransfer,
				formatMinute(step.StartMinute), formatMinute(step.EndMinute))
		}
	}
	if last := visits[len(visits)-1]; last.Node == destination && last.HasArrival {
		fmt.Fprintf(output, "\nОжидаемое прибытие: ~%s.\n", formatMinute(last.Arrival))
	}
	if hasLastTrain {
		fmt.Fprintln(output, "* — последний поезд; входы на станции закрываются в 22:00, приходите заранее.")
	}
}

func (p *Planner) buildVisits(steps []JourneyStep, start, startMinute int, mode TravelMode) ([]stationVisit, bool) {
	visits := []stationVisit{{Node: start}}
	if mode == ArriveAtStation {
		visits[0].Arrival = startMinute
		visits[0].HasArrival = true
	}
	hasLastTrain := false
	for _, step := range steps {
		current := &visits[len(visits)-1]
		if step.Kind == transferStep {
			current.Departure = step.StartMinute
			current.HasDeparture = true
			current.DepartureByWalk = true
			visits = append(visits, stationVisit{
				Node:             step.To,
				Arrival:          step.EndMinute,
				HasArrival:       true,
				ArrivalEstimated: true,
			})
			continue
		}

		current.Departure = step.StartMinute
		current.HasDeparture = true
		current.DepartureEstimate = false
		current.DepartureByWalk = false
		current.Train = step.Train
		if step.Train.LastTrain {
			hasLastTrain = true
		}
		for stationIndex := step.FromIndex + step.Direction; ; stationIndex += step.Direction {
			node := nodeFor(p, step.LineIndex, stationIndex)
			arrival := step.StartMinute + abs(stationIndex-step.FromIndex)*minutesBetweenStations
			visit := stationVisit{
				Node:             node,
				Arrival:          arrival,
				HasArrival:       true,
				ArrivalEstimated: true,
			}
			if stationIndex != step.ToIndex {
				visit.Departure = arrival
				visit.HasDeparture = true
				visit.DepartureEstimate = true
			}
			visits = append(visits, visit)
			if stationIndex == step.ToIndex {
				break
			}
		}
	}
	return visits, hasLastTrain
}

func (p *Planner) stationTitle(node int) string {
	location := p.Locations[node]
	return p.Lines[location.LineIndex].Stations[location.StationIndex].Title
}

func lineDirection(line Line, stationIndex int, heading string) int {
	if len(line.Stations) < 2 {
		return 0
	}
	heading = strings.ToLower(heading)
	first := strings.ToLower(stationName(line.Stations[0].Title))
	last := strings.ToLower(stationName(line.Stations[len(line.Stations)-1].Title))
	if strings.Contains(heading, last) && stationIndex < len(line.Stations)-1 {
		return 1
	}
	if strings.Contains(heading, first) && stationIndex > 0 {
		return -1
	}
	return 0
}

func stationName(title string) string {
	return strings.TrimSpace(strings.TrimPrefix(title, "Станція "))
}

func nextDeparture(departures []Departure, notBefore int) (Departure, bool) {
	for _, departure := range departures {
		if departure.Minute >= notBefore {
			return departure, true
		}
	}
	return Departure{}, false
}

func readChoice(scanner *bufio.Scanner, output io.Writer, prompt string, max int) (int, error) {
	for {
		fmt.Fprint(output, prompt)
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("ввод завершён")
		}
		choice, err := strconv.Atoi(strings.TrimSpace(scanner.Text()))
		if err == nil && choice >= 1 && choice <= max {
			return choice, nil
		}
		fmt.Fprintf(output, "Введите число от 1 до %d.\n", max)
	}
}

func readClock(scanner *bufio.Scanner, output io.Writer, prompt string) (int, error) {
	for {
		fmt.Fprint(output, prompt)
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("ввод завершён")
		}
		minute, err := parseClock(scanner.Text())
		if err == nil {
			return minute, nil
		}
		fmt.Fprintln(output, "Неверное время. Пример: 08:35.")
	}
}

func parseClock(value string) (int, error) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("введите время в формате ЧЧ:ММ")
	}
	hour, hourErr := strconv.Atoi(parts[0])
	minute, minuteErr := strconv.Atoi(parts[1])
	if hourErr != nil || minuteErr != nil || hour < 0 || hour >= 24 || minute < 0 || minute >= 60 {
		return 0, fmt.Errorf("время должно быть в диапазоне 00:00–23:59")
	}
	return hour*60 + minute, nil
}

func formatMinute(minute int) string {
	dayOffset := minute / (24 * 60)
	minute %= 24 * 60
	formatted := fmt.Sprintf("%02d:%02d", minute/60, minute%60)
	if dayOffset > 0 {
		return fmt.Sprintf("%s (+%d день)", formatted, dayOffset)
	}
	return formatted
}

func formatDeparture(departure Departure) string {
	formatted := formatMinute(departure.Minute)
	if departure.LastTrain {
		return formatted + "*"
	}
	return formatted
}

func normalizePath(value string) string {
	return strings.TrimRight(value, "/")
}

func appendUnique(values []int, value int) []int {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func nodeFor(planner *Planner, lineIndex, stationIndex int) int {
	for node, location := range planner.Locations {
		if location.LineIndex == lineIndex && location.StationIndex == stationIndex {
			return node
		}
	}
	return -1
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
