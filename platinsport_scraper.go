// Platinsport Acestream Scraper
//
// Build for Raspberry Pi (from any machine):
//   GOOS=linux GOARCH=arm64 go build -o platinsport_scraper platinsport_scraper.go
//
// For older 32-bit Pi (Pi 3, Pi Zero 2):
//   GOOS=linux GOARCH=arm GOARM=7 go build -o platinsport_scraper platinsport_scraper.go
//
// Then just scp the single binary to your Pi and run it.

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const (
	BaseURL = "https://www.platinsport.com"
	Path    = "/link/source-list.php"
)

// ─────────────────────────────────────────────────────────────────────────────
// Data Structures
// ─────────────────────────────────────────────────────────────────────────────

type Stream struct {
	Country         string `json:"country"`
	FlagCountryCode string `json:"flag_country_code,omitempty"`
	AcestreamURL    string `json:"acestream_url"`
}

type Game struct {
	Country      string   `json:"country"`
	Competition  string   `json:"competition"`
	Match        string   `json:"match"`
	KickoffUTC   string   `json:"kickoff_utc,omitempty"`
	KickoffLocal string   `json:"kickoff_local,omitempty"`
	Streams      []Stream `json:"streams"`
}

type Output struct {
	Date   string `json:"date"`
	Source string `json:"source"`
	Games  []Game `json:"games"`
}

// ─────────────────────────────────────────────────────────────────────────────
// Key Generation
// ─────────────────────────────────────────────────────────────────────────────

func makeKey(dateStr string) string {
	raw := dateStr + "PLATINSPORT"
	return base64.StdEncoding.EncodeToString([]byte(raw))
}

// ─────────────────────────────────────────────────────────────────────────────
// HTTP Fetching
// ─────────────────────────────────────────────────────────────────────────────

func fetchHTML(dateStr string) (string, error) {
	key := makeKey(dateStr)
	fullURL := fmt.Sprintf("%s%s?key=%s", BaseURL, Path, key)

	// Create cookie jar
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(BaseURL)
	jar.SetCookies(u, []*http.Cookie{
		{Name: "disclaimer_accepted", Value: "true", Path: "/"},
	})

	client := &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,
	}

	req, err := http.NewRequest("GET", fullURL, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; PlatinsportScraper/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Referer", BaseURL+"/")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return "", err
	}

	html, _ := doc.Html()
	return html, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// Parsing Helpers
// ─────────────────────────────────────────────────────────────────────────────

func parseLeagueHeader(text string) (country, competition string) {
	text = strings.TrimSpace(collapseWhitespace(text))
	if idx := strings.Index(text, " - "); idx != -1 {
		return strings.TrimSpace(text[:idx]), strings.TrimSpace(text[idx+3:])
	}
	return "", text
}

func collapseWhitespace(s string) string {
	re := regexp.MustCompile(`\s+`)
	return re.ReplaceAllString(s, " ")
}

func parseTime(timeTag *goquery.Selection) (utc, local string) {
	if timeTag.Length() == 0 {
		return "", ""
	}

	dtStr, exists := timeTag.Attr("datetime")
	if !exists || dtStr == "" {
		return "", ""
	}

	// Parse ISO datetime
	var t time.Time
	var err error

	if strings.HasSuffix(dtStr, "Z") {
		t, err = time.Parse(time.RFC3339, dtStr)
	} else {
		t, err = time.Parse(time.RFC3339, dtStr)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05", dtStr)
		}
	}

	if err != nil {
		return "", ""
	}

	utc = t.UTC().Format(time.RFC3339)

	// Convert to Chicago time
	loc, err := time.LoadLocation("America/Chicago")
	if err == nil {
		local = t.In(loc).Format(time.RFC3339)
	}

	return utc, local
}

func countryFromFlagClass(classes string) string {
	for _, c := range strings.Fields(classes) {
		if strings.HasPrefix(c, "fi-") && c != "fi" {
			return strings.TrimPrefix(c, "fi-")
		}
	}
	return ""
}

func extractStreams(buttonGroup *goquery.Selection, fallbackCountry string) []Stream {
	var streams []Stream

	if buttonGroup.Length() == 0 {
		return streams
	}

	buttonGroup.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		href = strings.TrimSpace(href)

		if !strings.HasPrefix(href, "acestream://") {
			return
		}

		// Check for per-link flag
		flagCode := ""
		a.Find("span.fi").Each(func(_ int, span *goquery.Selection) {
			if classes, exists := span.Attr("class"); exists {
				if code := countryFromFlagClass(classes); code != "" {
					flagCode = code
				}
			}
		})

		streams = append(streams, Stream{
			Country:         fallbackCountry,
			FlagCountryCode: flagCode,
			AcestreamURL:    href,
		})
	})

	return streams
}

// ─────────────────────────────────────────────────────────────────────────────
// Main Parser
// ─────────────────────────────────────────────────────────────────────────────

func extractGames(html string) (*Output, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, err
	}

	// Try to find the main container
	container := doc.Find(".myDiv1")
	if container.Length() == 0 {
		container = doc.Find("body")
	}

	var games []Game
	var currentCountry, currentCompetition string

	// Iterate through p and div elements
	container.Find("p, div").Each(func(_ int, node *goquery.Selection) {
		// League header <p>Country - Competition</p>
		if goquery.NodeName(node) == "p" {
			text := node.Text()
			currentCountry, currentCompetition = parseLeagueHeader(text)
			return
		}

		// Match row
		if goquery.NodeName(node) == "div" && node.HasClass("match-title-bar") {
			timeTag := node.Find("time")
			kickoffUTC, kickoffLocal := parseTime(timeTag)

			// Get match title (excluding time tag text)
			timeTag.Remove()
			matchTitle := strings.TrimSpace(collapseWhitespace(node.Text()))

			// Find next sibling button-group for streams
			buttonGroup := node.Next()
			if !buttonGroup.HasClass("button-group") {
				buttonGroup = node.NextFiltered(".button-group")
			}
			streams := extractStreams(buttonGroup, currentCountry)

			games = append(games, Game{
				Country:      currentCountry,
				Competition:  currentCompetition,
				Match:        matchTitle,
				KickoffUTC:   kickoffUTC,
				KickoffLocal: kickoffLocal,
				Streams:      streams,
			})
		}
	})

	return &Output{
		Date:   time.Now().Format("2006-01-02"),
		Source: BaseURL + Path,
		Games:  games,
	}, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// Main
// ─────────────────────────────────────────────────────────────────────────────

func main() {
	targetDate := time.Now().Format("2006-01-02")

	// Allow override via command line
	if len(os.Args) > 1 {
		targetDate = os.Args[1]
	}

	fmt.Fprintf(os.Stderr, "Fetching data for %s...\n", targetDate)

	html, err := fetchHTML(targetDate)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error fetching HTML: %v\n", err)
		os.Exit(1)
	}

	data, err := extractGames(html)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing HTML: %v\n", err)
		os.Exit(1)
	}

	// Pretty print JSON
	jsonBytes, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error encoding JSON: %v\n", err)
		os.Exit(1)
	}

	// Print to stdout
	fmt.Println(string(jsonBytes))

	// Save to file
	err = os.WriteFile("source-list.json", jsonBytes, 0644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error writing file: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintf(os.Stderr, "Saved source-list.json (%d games found)\n", len(data.Games))
}
