import base64
import json
from datetime import date, datetime
import requests
from bs4 import BeautifulSoup

BASE = "https://www.platinsport.com"
PATH = "/link/source-list.php"

# Optional: local time conversion (Windows needs tzdata installed)
try:
    from zoneinfo import ZoneInfo
    LOCAL_TZ = ZoneInfo("America/Chicago")
except Exception:
    LOCAL_TZ = None


def make_key(d: str) -> str:
    raw = f"{d}PLATINSPORT"
    return base64.b64encode(raw.encode("utf-8")).decode("ascii")


def fetch_html(d: str) -> str:
    key = make_key(d)
    url = f"{BASE}{PATH}?key={key}"

    s = requests.Session()
    s.cookies.set("disclaimer_accepted", "true", domain="www.platinsport.com", path="/")

    headers = {
        "User-Agent": "Mozilla/5.0 (compatible; PlatinsportScraper/1.0)",
        "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
        "Referer": BASE + "/",
    }

    r = s.get(url, headers=headers, timeout=30)
    r.raise_for_status()
    return r.text


def parse_league_header(text: str) -> tuple[str, str]:
    t = " ".join(text.split()).strip()
    if " - " in t:
        country, comp = t.split(" - ", 1)
        return country.strip(), comp.strip()
    return "", t


def parse_time(time_tag):
    if not time_tag:
        return None, None
    dt_str = time_tag.get("datetime")
    if not dt_str:
        return None, None

    if dt_str.endswith("Z"):
        dt_utc = datetime.fromisoformat(dt_str.replace("Z", "+00:00"))
    else:
        dt_utc = datetime.fromisoformat(dt_str)

    kickoff_utc = dt_utc.isoformat()
    if LOCAL_TZ:
        kickoff_local = dt_utc.astimezone(LOCAL_TZ).isoformat()
    else:
        kickoff_local = None

    return kickoff_utc, kickoff_local


def country_from_flag_class(classes: list[str]) -> str | None:
    """
    If a link contains a flag span like: <span class="fi fi-gb"></span>
    return "gb" (country code). You can map this to names if you want.
    """
    for c in classes:
        if c.startswith("fi-") and c != "fi":
            return c.replace("fi-", "").lower()
    return None


def extract_streams(button_group_div, fallback_country: str):
    """
    Returns list of streams, each with country + acestream_url.
    If per-link flag exists, use it; otherwise fallback to league country.
    """
    streams = []
    if not button_group_div:
        return streams

    for a in button_group_div.find_all("a", href=True):
        href = a["href"].strip()
        if not href.startswith("acestream://"):
            continue

        # Try to detect a per-link flag (if present)
        flag_country_code = None
        flag_span = a.find("span", class_=lambda x: x and "fi" in x.split())
        if flag_span and flag_span.get("class"):
            flag_country_code = country_from_flag_class(flag_span.get("class", []))

        streams.append({
            # If you want the full country name always, keep fallback_country
            # If you want per-link country code when present, include both:
            "country": fallback_country,
            "flag_country_code": flag_country_code,  # e.g., "gb" or None
            "acestream_url": href,
        })

    return streams


def extract_games(html: str) -> dict:
    soup = BeautifulSoup(html, "lxml")
    container = soup.select_one(".myDiv1") or soup

    games = []
    current_country = ""
    current_competition = ""

    for node in container.find_all(["p", "div"], recursive=True):
        # League header <p>Country - Competition</p>
        if node.name == "p":
            current_country, current_competition = parse_league_header(
                node.get_text(" ", strip=True)
            )
            continue

        # Match row
        if node.name == "div" and "match-title-bar" in (node.get("class") or []):
            time_tag = node.find("time")
            kickoff_utc, kickoff_local = parse_time(time_tag)

            # Match title excluding <time>
            node_copy = BeautifulSoup(str(node), "lxml").find("div")
            ttag = node_copy.find("time")
            if ttag:
                ttag.extract()
            match_title = node_copy.get_text(" ", strip=True)

            # Streams live in the next sibling .button-group
            btn = node.find_next_sibling("div", class_="button-group")
            streams = extract_streams(btn, current_country)

            games.append({
                "country": current_country,
                "competition": current_competition,
                "match": match_title,
                "kickoff_utc": kickoff_utc,
                "kickoff_local": kickoff_local,
                "streams": streams,  # each includes country + url
            })

    return {
        "date": date.today().isoformat(),
        "source": f"{BASE}{PATH}",
        "games": games,
    }


if __name__ == "__main__":
    target_date = date.today().isoformat()  # or "2026-01-07"
    html = fetch_html(target_date)

    data = extract_games(html)

    print(json.dumps(data, indent=2, ensure_ascii=False))
    with open("source-list.json", "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)

    print("Saved source-list.json")
