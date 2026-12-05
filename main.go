package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const siteURL = "https://www.metro.kharkiv.ua/"

type Page struct {
	Title   string
	Content *html.Node
	PageURL *neturl.URL
	BaseURL *neturl.URL
}

func main() {
	cliMode := flag.Bool("cli", false, "использовать интерфейс командной строки")
	address := flag.String("addr", "127.0.0.1:8080", "адрес веб-сервера")
	exportData := flag.String("export-data", "", "сохранить расписание в JSON вместо запуска сервера")
	flag.Parse()

	pagePath := "hkrafiky-krukhu-poizdiv-u-budni-dni/"
	if today := time.Now().Weekday(); today == time.Saturday || today == time.Sunday {
		pagePath = "hkrafiky-krukhu-poizdiv-u-vykhidni-dni/"
	}

	client := &http.Client{Timeout: 15 * time.Second}
	fmt.Println("Загружаю расписание метро...")
	lines, err := loadNetwork(client, siteURL+pagePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка получения расписания:", err)
		os.Exit(1)
	}
	if *exportData != "" {
		if err := exportScheduleData(*exportData, lines); err != nil {
			fmt.Fprintln(os.Stderr, "Ошибка сохранения расписания:", err)
			os.Exit(1)
		}
		fmt.Println("Расписание сохранено:", *exportData)
		return
	}
	if *cliMode {
		if err := runPlanner(lines, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "Ошибка:", err)
			os.Exit(1)
		}
		return
	}
	if err := startWebServer(lines, *address); err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}
}

func loadNetwork(client *http.Client, scheduleURL string) ([]Line, error) {
	lines, err := fetchPage(client, scheduleURL)
	if err != nil {
		return nil, err
	}

	lineURLs, err := pageLinks(lines)
	if err != nil {
		return nil, err
	}

	var network []Line
	for _, lineURL := range lineURLs {
		line, err := fetchPage(client, lineURL.String())
		if err != nil {
			return nil, err
		}
		stationURLs, err := pageLinks(line)
		if err != nil {
			return nil, err
		}

		metroLine := Line{Title: cleanDisplayTitle(line.Title)}
		for _, stationURL := range stationURLs {
			station, err := fetchPage(client, stationURL.String())
			if err != nil {
				return nil, err
			}
			schedules := parseSchedules(station.Content)
			if len(schedules) == 0 {
				return nil, fmt.Errorf("на странице станции %q не найдена таблица расписания", station.Title)
			}
			metroLine.Stations = append(metroLine.Stations, Station{
				Title:        cleanDisplayTitle(station.Title),
				PagePath:     station.PageURL.Path,
				Schedules:    schedules,
				TransferPath: transferPaths(station),
			})
		}
		network = append(network, metroLine)
	}

	if len(network) == 0 {
		return nil, fmt.Errorf("не найдены линии метро")
	}
	return network, nil
}

func fetchPage(client *http.Client, pageURL string) (*Page, error) {
	resp, err := client.Get(pageURL)
	if err != nil {
		return nil, fmt.Errorf("запрос %s: %w", pageURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("запрос %s вернул статус %s", pageURL, resp.Status)
	}

	doc, err := html.Parse(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, fmt.Errorf("разбор HTML %s: %w", pageURL, err)
	}

	content := findByClass(doc, "content-text")
	if content == nil {
		return nil, fmt.Errorf("в HTML %s не найден блок content-text", pageURL)
	}

	parsedURL, err := neturl.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("неверный URL %s: %w", pageURL, err)
	}
	baseURL := parsedURL
	if base := findElement(doc, "base"); base != nil {
		for _, attr := range base.Attr {
			if attr.Key == "href" {
				reference, err := neturl.Parse(attr.Val)
				if err != nil {
					return nil, fmt.Errorf("неверный base URL на странице %s: %w", pageURL, err)
				}
				baseURL = parsedURL.ResolveReference(reference)
				break
			}
		}
	}

	return &Page{
		Title:   textContent(findByClass(doc, "block-title")),
		Content: content,
		PageURL: parsedURL,
		BaseURL: baseURL,
	}, nil
}

func pageLinks(page *Page) ([]*neturl.URL, error) {
	var links []*neturl.URL
	seen := make(map[string]bool)

	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" {
			for _, attr := range node.Attr {
				if attr.Key != "href" {
					continue
				}
				reference, err := neturl.Parse(strings.TrimSpace(attr.Val))
				if err != nil {
					break
				}
				link := page.BaseURL.ResolveReference(reference)
				if link.Host != page.PageURL.Host || link.Path == page.PageURL.Path {
					break
				}
				if !seen[link.String()] {
					seen[link.String()] = true
					links = append(links, link)
				}
				break
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(page.Content)

	if len(links) == 0 {
		return nil, fmt.Errorf("на странице %s не найдены ссылки на страницы расписания", page.PageURL)
	}
	return links, nil
}

func parseSchedules(content *html.Node) []Schedule {
	var schedules []Schedule
	var direction string

	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "table" {
			departures := parseTable(node)
			if len(departures) > 0 {
				schedules = append(schedules, Schedule{
					Direction:  direction,
					Departures: departures,
				})
				direction = ""
			}
			return
		}
		if node.Type == html.ElementNode && node.Data == "h3" {
			if heading := textContent(node); heading != "" {
				direction = heading
			}
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(content)
	return schedules
}

func parseTable(table *html.Node) []Departure {
	var departures []Departure
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "tr" {
			cells := rowCells(node)
			if len(cells) >= 2 {
				hourText := strings.TrimSuffix(strings.TrimSpace(cells[0]), ":")
				hour, err := strconv.Atoi(hourText)
				if err == nil && hour >= 0 && hour <= 23 {
					for _, minute := range cells[1:] {
						minute = strings.TrimSpace(minute)
						lastTrain := strings.HasSuffix(minute, "*")
						minute = strings.TrimSuffix(minute, "*")
						minuteValue, err := strconv.Atoi(minute)
						if err == nil && minuteValue >= 0 && minuteValue < 60 {
							departures = append(departures, Departure{
								Minute:    hour*60 + minuteValue,
								LastTrain: lastTrain,
							})
						}
					}
				}
			}
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(table)
	return departures
}

func transferPaths(page *Page) []string {
	var paths []string
	seen := make(map[string]bool)

	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" &&
			strings.Contains(strings.ToLower(textContent(node)), "пересадка") {
			for _, attr := range node.Attr {
				if attr.Key != "href" {
					continue
				}
				reference, err := neturl.Parse(strings.TrimSpace(attr.Val))
				if err != nil {
					break
				}
				link := page.BaseURL.ResolveReference(reference)
				if link.Host == page.PageURL.Host && !seen[link.Path] {
					seen[link.Path] = true
					paths = append(paths, link.Path)
				}
				break
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(page.Content)
	return paths
}

func rowCells(row *html.Node) []string {
	var cells []string
	for child := row.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && (child.Data == "td" || child.Data == "th") {
			cells = append(cells, textContent(child))
		}
	}
	return cells
}

func findByClass(root *html.Node, className string) *html.Node {
	if root == nil {
		return nil
	}
	if root.Type == html.ElementNode {
		for _, attr := range root.Attr {
			if attr.Key == "class" {
				for _, class := range strings.Fields(attr.Val) {
					if class == className {
						return root
					}
				}
			}
		}
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if found := findByClass(child, className); found != nil {
			return found
		}
	}
	return nil
}

func findElement(root *html.Node, tagName string) *html.Node {
	if root == nil {
		return nil
	}
	if root.Type == html.ElementNode && root.Data == tagName {
		return root
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if found := findElement(child, tagName); found != nil {
			return found
		}
	}
	return nil
}

func textContent(node *html.Node) string {
	if node == nil {
		return ""
	}
	var text strings.Builder
	var visit func(*html.Node)
	visit = func(current *html.Node) {
		if current.Type == html.TextNode {
			text.WriteString(current.Data)
			text.WriteByte(' ')
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(node)
	return strings.Join(strings.Fields(text.String()), " ")
}

func cleanDisplayTitle(title string) string {
	title = strings.TrimSpace(title)
	lower := strings.ToLower(title)
	for _, suffix := range []string{
		"(вихідні дні)",
		"(вихідні)",
		"(выходные дни)",
		"(выходные)",
	} {
		if strings.HasSuffix(lower, suffix) {
			return strings.TrimSpace(title[:len(title)-len(suffix)])
		}
	}
	return title
}
