# platinsport-scraper

Scrapes Platinsport's daily source list into clean JSON of football matches and
their Acestream links. Built to run as a single binary on a Raspberry Pi.

## What it does

- Builds the daily `key` (base64 of `<date>PLATINSPORT`) and fetches
  `source-list.php`.
- Parses out each game — country, competition, match, kickoff (UTC + local) —
  and the Acestream streams under it.
- Spits it all out as structured JSON (`source-list.json` is a sample).

There's a Python prototype (`t.py`) and the Go rewrite (`platinsport_scraper.go`)
that the rest of this is built around.

## Build & run

Locally:

```bash
go run platinsport_scraper.go
```

Cross-compile for a Pi and copy the single binary over:

```bash
# 64-bit Pi (Pi 4/5, Zero 2 on 64-bit OS)
GOOS=linux GOARCH=arm64 go build -o platinsport_scraper platinsport_scraper.go

# older 32-bit Pi
GOOS=linux GOARCH=arm GOARM=7 go build -o platinsport_scraper platinsport_scraper.go
```
