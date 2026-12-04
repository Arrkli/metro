package main

import (
	"bufio"
	"container/heap"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	scheduledDeparturesToShow      = 5
	estimatedHalfMinutesPerSegment = 5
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

type Location struct {
	LineIndex    int
	StationIndex int
}

type PathStep struct {
	Kind      stepKind
	From      int
	To        int
	LineIndex int
	Direction int
}

type stepKind int

const (
	rideStep stepKind = iota + 1
	transferStep
)

type Planner struct {
	Lines     []Line
	Locations []Location
	Transfers map[int][]int
}

type scheduleLeg struct {
	From             string
	To               string
	Direction        string
	Stations         []string
	Departures       []string
	PlannedDeparture string
	EstimatedArrival string
}

type scheduleTransfer struct {
	From string
	To   string
}

type scheduleVisit struct {
	Station string
	Time    string
	Event   string
}

type schedulePath struct {
	Stations                    []string
	Legs                        []scheduleLeg
	Transfers                   []scheduleTransfer
	Visits                      []scheduleVisit
	StartDeparture              string
	EstimatedArrival            string
	EstimatedArrivalHalfMinutes int
}

var errNoScheduledDeparture = errors.New("нет подходящего отправления")

type queueItem struct {
	Node int
	Cost int
}

type priorityQueue []*queueItem

func (q priorityQueue) Len() int           { return len(q) }
func (q priorityQueue) Less(i, j int) bool { return q[i].Cost < q[j].Cost }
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
	fmt.Fprintln(output, "\nВыберите станции отправления и назначения:")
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

	startMinute, err := readClock(scanner, output, "Показывать отправления не раньше (ЧЧ:ММ): ")
	if err != nil {
		return err
	}

	steps, err := planner.FindPath(start, destination)
	if err != nil {
		return err
	}
	path, err := planner.buildTimetablePath(steps, startMinute)
	if err != nil {
		return err
	}
	planner.printTimetablePath(output, path)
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

func (p *Planner) FindPath(start, destination int) ([]PathStep, error) {
	if start < 0 || start >= len(p.Locations) || destination < 0 || destination >= len(p.Locations) {
		return nil, fmt.Errorf("номер станции вне диапазона")
	}
	if start == destination {
		return nil, fmt.Errorf("станции отправления и назначения совпадают")
	}

	distances := make([]int, len(p.Locations))
	visited := make([]bool, len(p.Locations))
	previous := make([]PathStep, len(p.Locations))
	hasPrevious := make([]bool, len(p.Locations))
	for node := range distances {
		distances[node] = int(^uint(0) >> 1)
	}
	distances[start] = 0

	queue := priorityQueue{&queueItem{Node: start, Cost: 0}}
	heap.Init(&queue)
	transferCost := len(p.Locations) + 1
	for queue.Len() > 0 {
		current := heap.Pop(&queue).(*queueItem)
		if visited[current.Node] || current.Cost != distances[current.Node] {
			continue
		}
		if current.Node == destination {
			break
		}
		visited[current.Node] = true

		for _, next := range p.Transfers[current.Node] {
			step := PathStep{Kind: transferStep, From: current.Node, To: next}
			p.relaxPath(step, current.Cost+transferCost, distances, previous, hasPrevious, &queue)
		}

		location := p.Locations[current.Node]
		line := p.Lines[location.LineIndex]
		for _, direction := range []int{-1, 1} {
			nextStation := location.StationIndex + direction
			if nextStation < 0 || nextStation >= len(line.Stations) {
				continue
			}
			next := nodeFor(p, location.LineIndex, nextStation)
			step := PathStep{
				Kind:      rideStep,
				From:      current.Node,
				To:        next,
				LineIndex: location.LineIndex,
				Direction: direction,
			}
			p.relaxPath(step, current.Cost+1, distances, previous, hasPrevious, &queue)
		}
	}

	if distances[destination] == int(^uint(0)>>1) {
		return nil, fmt.Errorf("не найден путь между выбранными станциями")
	}

	var steps []PathStep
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

func (p *Planner) relaxPath(
	step PathStep,
	cost int,
	distances []int,
	previous []PathStep,
	hasPrevious []bool,
	queue *priorityQueue,
) {
	if cost >= distances[step.To] {
		return
	}
	distances[step.To] = cost
	previous[step.To] = step
	hasPrevious[step.To] = true
	heap.Push(queue, &queueItem{Node: step.To, Cost: cost})
}

func (p *Planner) buildTimetablePath(steps []PathStep, notBefore int) (schedulePath, error) {
	path := schedulePath{}
	for index := 0; index < len(steps); {
		step := steps[index]
		if len(path.Stations) == 0 {
			path.Stations = append(path.Stations, p.stationTitle(step.From))
		}
		if step.Kind == transferStep {
			path.Transfers = append(path.Transfers, scheduleTransfer{
				From: p.stationTitle(step.From),
				To:   p.stationTitle(step.To),
			})
			path.Stations = append(path.Stations, p.stationTitle(step.To))
			index++
			continue
		}

		from := p.Locations[step.From]
		line := p.Lines[step.LineIndex]
		leg := scheduleLeg{
			From:     p.stationTitle(step.From),
			Stations: []string{p.stationTitle(step.From)},
		}
		for index < len(steps) && steps[index].Kind == rideStep &&
			steps[index].LineIndex == step.LineIndex && steps[index].Direction == step.Direction {
			leg.To = p.stationTitle(steps[index].To)
			leg.Stations = append(leg.Stations, leg.To)
			path.Stations = append(path.Stations, leg.To)
			index++
		}

		station := line.Stations[from.StationIndex]
		var matchingSchedule *Schedule
		for scheduleIndex := range station.Schedules {
			schedule := &station.Schedules[scheduleIndex]
			if lineDirection(line, from.StationIndex, schedule.Direction) == step.Direction {
				matchingSchedule = schedule
				break
			}
		}
		if matchingSchedule == nil {
			return schedulePath{}, fmt.Errorf("в расписании станции %q нет отправлений в нужном направлении", station.Title)
		}
		leg.Direction = matchingSchedule.Direction
		for _, departure := range matchingSchedule.Departures {
			if departure.Minute < notBefore {
				continue
			}
			leg.Departures = append(leg.Departures, formatDeparture(departure))
			if len(leg.Departures) == scheduledDeparturesToShow {
				break
			}
		}
		path.Legs = append(path.Legs, leg)
	}
	return path, nil
}

func (p *Planner) estimateTimetablePath(steps []PathStep, notBefore, transferMinutes int) (schedulePath, error) {
	if transferMinutes < 0 || transferMinutes > 60 {
		return schedulePath{}, fmt.Errorf("время пересадки должно быть от 0 до 60 минут")
	}

	path := schedulePath{}
	readyHalfMinutes := notBefore * 2
	for index := 0; index < len(steps); {
		step := steps[index]
		if len(path.Stations) == 0 {
			path.Stations = append(path.Stations, p.stationTitle(step.From))
		}
		if step.Kind == transferStep {
			path.Transfers = append(path.Transfers, scheduleTransfer{
				From: p.stationTitle(step.From),
				To:   p.stationTitle(step.To),
			})
			path.Stations = append(path.Stations, p.stationTitle(step.To))
			readyHalfMinutes += transferMinutes * 2
			path.Visits = append(path.Visits, scheduleVisit{
				Station: p.stationTitle(step.To),
				Time:    "~" + formatHalfMinute(readyHalfMinutes),
				Event:   fmt.Sprintf("Пересадка, +%d мин (оценка)", transferMinutes),
			})
			index++
			continue
		}

		from := p.Locations[step.From]
		line := p.Lines[step.LineIndex]
		leg := scheduleLeg{
			From:     p.stationTitle(step.From),
			Stations: []string{p.stationTitle(step.From)},
		}
		segmentCount := 0
		for index < len(steps) && steps[index].Kind == rideStep &&
			steps[index].LineIndex == step.LineIndex && steps[index].Direction == step.Direction {
			leg.To = p.stationTitle(steps[index].To)
			leg.Stations = append(leg.Stations, leg.To)
			path.Stations = append(path.Stations, leg.To)
			segmentCount++
			index++
		}

		station := line.Stations[from.StationIndex]
		var matchingSchedule *Schedule
		for scheduleIndex := range station.Schedules {
			schedule := &station.Schedules[scheduleIndex]
			if lineDirection(line, from.StationIndex, schedule.Direction) == step.Direction {
				matchingSchedule = schedule
				break
			}
		}
		if matchingSchedule == nil {
			return schedulePath{}, fmt.Errorf("в расписании станции %q нет отправлений в нужном направлении", station.Title)
		}
		departure, ok := nextDepartureAtHalfMinute(matchingSchedule.Departures, readyHalfMinutes)
		if !ok {
			return schedulePath{}, fmt.Errorf("%w после %s на станции %q",
				errNoScheduledDeparture, formatHalfMinute(readyHalfMinutes), station.Title)
		}

		leg.Direction = matchingSchedule.Direction
		leg.PlannedDeparture = formatDeparture(departure)
		path.Visits = append(path.Visits, scheduleVisit{
			Station: p.stationTitle(step.From),
			Time:    leg.PlannedDeparture,
			Event:   "Отправление по расписанию",
		})
		for stationOffset := 1; stationOffset < len(leg.Stations); stationOffset++ {
			arrivalHalfMinutes := departure.Minute*2 + stationOffset*estimatedHalfMinutesPerSegment
			path.Visits = append(path.Visits, scheduleVisit{
				Station: leg.Stations[stationOffset],
				Time:    "~" + formatHalfMinute(arrivalHalfMinutes),
				Event:   "Прибытие, +2,5 мин (оценка)",
			})
		}
		readyHalfMinutes = departure.Minute*2 + segmentCount*estimatedHalfMinutesPerSegment
		leg.EstimatedArrival = formatHalfMinute(readyHalfMinutes)
		path.Legs = append(path.Legs, leg)
		if path.StartDeparture == "" {
			path.StartDeparture = leg.PlannedDeparture
		}
	}

	if len(path.Legs) == 0 {
		return schedulePath{}, fmt.Errorf("в маршруте нет участка поездки")
	}
	path.EstimatedArrivalHalfMinutes = readyHalfMinutes
	path.EstimatedArrival = formatHalfMinute(readyHalfMinutes)
	return path, nil
}

func (p *Planner) latestEstimatedTimetablePath(steps []PathStep, deadline, transferMinutes int) (schedulePath, error) {
	earliest, err := p.estimateTimetablePath(steps, 0, transferMinutes)
	if err != nil {
		return schedulePath{}, err
	}
	if earliest.EstimatedArrivalHalfMinutes > deadline*2 {
		return schedulePath{}, fmt.Errorf("даже самый ранний расчётный маршрут прибывает позже %s",
			formatMinute(deadline))
	}

	latest := earliest
	low, high := 0, deadline
	for low <= high {
		middle := low + (high-low)/2
		candidate, err := p.estimateTimetablePath(steps, middle, transferMinutes)
		if err != nil {
			if errors.Is(err, errNoScheduledDeparture) {
				high = middle - 1
				continue
			}
			return schedulePath{}, err
		}
		if candidate.EstimatedArrivalHalfMinutes <= deadline*2 {
			latest = candidate
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	return latest, nil
}

func (p *Planner) printTimetablePath(output io.Writer, path schedulePath) {
	fmt.Fprintln(output, "\nПуть выбран по минимальному числу пересадок, затем по числу станций.")
	fmt.Fprintf(output, "Станции: %s\n", strings.Join(path.Stations, " → "))
	for _, leg := range path.Legs {
		fmt.Fprintf(output, "\nУчасток: %s → %s\nНаправление: %s\n", leg.From, leg.To, leg.Direction)
		if len(leg.Departures) == 0 {
			fmt.Fprintln(output, "В расписании нет отправлений после выбранного времени.")
			continue
		}
		fmt.Fprintf(output, "Ближайшие отправления из расписания: %s\n", strings.Join(leg.Departures, ", "))
	}
	for _, transfer := range path.Transfers {
		fmt.Fprintf(output, "\nПересадка по схеме: %s → %s (время пересадки не рассчитывается).\n",
			transfer.From, transfer.To)
	}
	fmt.Fprintln(output, "\nВремя прибытия и успеваемость пересадок не рассчитываются: этих данных нет в расписании.")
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

func nextDepartureAtHalfMinute(departures []Departure, notBeforeHalfMinutes int) (Departure, bool) {
	var next Departure
	found := false
	for _, departure := range departures {
		if departure.Minute*2 >= notBeforeHalfMinutes && (!found || departure.Minute < next.Minute) {
			next = departure
			found = true
		}
	}
	return next, found
}

func stationName(title string) string {
	return strings.TrimSpace(strings.TrimPrefix(title, "Станція "))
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

func formatHalfMinute(halfMinutes int) string {
	dayOffset := halfMinutes / (24 * 60 * 2)
	clockHalfMinutes := halfMinutes % (24 * 60 * 2)
	clockMinutes := clockHalfMinutes / 2
	formatted := fmt.Sprintf("%02d:%02d", clockMinutes/60, clockMinutes%60)
	if clockHalfMinutes%2 != 0 {
		formatted += ":30"
	}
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
