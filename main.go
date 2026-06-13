// tomba-algolia: find the email addresses of sites running Algolia search, using the Tomba
// Technology Finder + Domain Search APIs.
//
// For each domain it: (1) GET /technology to confirm the domain runs Algolia
// (Site search); (2) if so, GET /domain-search to return the emails found on it.
//
// This CLI is also a working reference for calling the Tomba REST API directly
// from Go — no SDK, just net/http.
package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/olekukonko/tablewriter"
)

const (
	version     = "0.1.0"
	apiBase     = "https://api.tomba.io/v1"
	httpTimeout = 30 * time.Second

	// The technology this build targets.
	techName  = "Algolia"
	techSlug  = "algolia"
	techMatch = "algolia" // slug stem used to confirm detection
)

// Tomba's /domain-search only accepts these page sizes.
var validLimits = []int{5, 10, 50, 100}

type outputFormat int

const (
	outputTable outputFormat = iota
	outputJSON
	outputCSV
)

type row struct {
	Domain     string `json:"domain"`
	Email      string `json:"email"`
	Name       string `json:"full_name"`
	Position   string `json:"position"`
	Department string `json:"department"`
	Type       string `json:"type"`
	Score      int    `json:"score"`
	Status     string `json:"verification_status"`
}

type apiError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type technologyResp struct {
	Data []struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"data"`
	Errors *apiError `json:"errors,omitempty"`
}

type domainSearchResp struct {
	Data struct {
		Emails []struct {
			Email        string `json:"email"`
			FullName     string `json:"full_name"`
			Type         string `json:"type"`
			Position     string `json:"position"`
			Department   string `json:"department"`
			Score        int    `json:"score"`
			Verification struct {
				Status string `json:"status"`
			} `json:"verification"`
		} `json:"emails"`
	} `json:"data"`
	Errors *apiError `json:"errors,omitempty"`
}

type client struct {
	key    string
	secret string
	http   *http.Client
}

func newClient(key, secret string) *client {
	return &client{key: key, secret: secret, http: &http.Client{Timeout: httpTimeout}}
}

func (c *client) get(ctx context.Context, endpoint string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Tomba-Key", c.key)
	req.Header.Set("X-Tomba-Secret", c.secret)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "tomba-algolia/"+version)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("parse response: %w (body: %s)", err, truncate(string(body), 200))
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	return nil
}

// detects reports whether the domain runs the target technology.
func (c *client) detects(ctx context.Context, domain string) (bool, error) {
	q := url.Values{"domain": {domain}}
	var out technologyResp
	if err := c.get(ctx, apiBase+"/technology?"+q.Encode(), &out); err != nil {
		return false, err
	}
	if out.Errors != nil {
		return false, fmt.Errorf("api: %s (%d)", out.Errors.Message, out.Errors.Code)
	}
	for _, t := range out.Data {
		if t.Slug == techMatch || strings.HasPrefix(t.Slug, techMatch+"-") {
			return true, nil
		}
	}
	return false, nil
}

func (c *client) search(ctx context.Context, domain string, limit int) (*domainSearchResp, error) {
	q := url.Values{"domain": {domain}, "limit": {strconv.Itoa(snapLimit(limit))}}
	var out domainSearchResp
	if err := c.get(ctx, apiBase+"/domain-search?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	if out.Errors != nil {
		return nil, fmt.Errorf("api: %s (%d)", out.Errors.Message, out.Errors.Code)
	}
	return &out, nil
}

func snapLimit(n int) int {
	for _, v := range validLimits {
		if n <= v {
			return v
		}
	}
	return validLimits[len(validLimits)-1]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func main() {
	var (
		asJSON      = flag.Bool("json", false, "output as JSON")
		asCSV       = flag.Bool("csv", false, "output as CSV")
		limit       = flag.Int("limit", 10, "emails per domain (snapped to 5, 10, 50, or 100)")
		all         = flag.Bool("all", false, "skip the "+techName+" detection gate; return emails for every domain")
		showVersion = flag.Bool("version", false, "print version and exit")
	)
	flag.Usage = usage
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	format := outputTable
	if *asJSON {
		format = outputJSON
	} else if *asCSV {
		format = outputCSV
	}

	domains, err := readDomains(flag.Args())
	if err != nil {
		fatal(err)
	}
	if len(domains) == 0 {
		usage()
		os.Exit(2)
	}

	key, secret, err := credentials()
	if err != nil {
		fatal(err)
	}

	cli := newClient(key, secret)
	rows, errs := collect(cli, domains, *limit, *all)
	if err := render(rows, format); err != nil {
		fatal(err)
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "warn: %s\n", e)
		}
		os.Exit(1)
	}
}

func credentials() (string, string, error) {
	key := strings.TrimSpace(os.Getenv("TOMBA_KEY"))
	secret := strings.TrimSpace(os.Getenv("TOMBA_SECRET"))
	if key == "" || secret == "" {
		return "", "", errors.New("set TOMBA_KEY and TOMBA_SECRET environment variables (get one at https://app.tomba.io/auth/register)")
	}
	return key, secret, nil
}

func readDomains(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if d := strings.TrimSpace(a); d != "" {
			out = append(out, d)
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	stat, err := os.Stdin.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect stdin: %w", err)
	}
	if (stat.Mode() & os.ModeCharDevice) != 0 {
		return out, nil
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if d := strings.TrimSpace(scanner.Text()); d != "" {
			out = append(out, d)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read stdin: %w", err)
	}
	return out, nil
}

func collect(cli *client, domains []string, limit int, all bool) ([]row, []error) {
	var rows []row
	var errs []error
	ctx := context.Background()
	for _, d := range domains {
		if !all {
			ok, err := cli.detects(ctx, d)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", d, err))
				continue
			}
			if !ok {
				fmt.Fprintf(os.Stderr, "skip: %s does not appear to run %s (use --all to search anyway)\n", d, techName)
				continue
			}
		}
		resp, err := cli.search(ctx, d, limit)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d, err))
			continue
		}
		for _, e := range resp.Data.Emails {
			rows = append(rows, row{
				Domain: d, Email: e.Email, Name: e.FullName, Position: e.Position,
				Department: e.Department, Type: e.Type, Score: e.Score, Status: e.Verification.Status,
			})
		}
	}
	return rows, errs
}

func render(rows []row, format outputFormat) error {
	switch format {
	case outputJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)

	case outputCSV:
		w := csv.NewWriter(os.Stdout)
		if err := w.Write([]string{"domain", "email", "full_name", "position", "department", "type", "score", "status"}); err != nil {
			return err
		}
		for _, r := range rows {
			if err := w.Write([]string{r.Domain, r.Email, r.Name, r.Position, r.Department, r.Type, strconv.Itoa(r.Score), r.Status}); err != nil {
				return err
			}
		}
		w.Flush()
		return w.Error()

	default:
		t := tablewriter.NewWriter(os.Stdout)
		t.SetHeader([]string{"Domain", "Email", "Name", "Position", "Score", "Status"})
		t.SetAutoWrapText(false)
		t.SetBorder(false)
		for _, r := range rows {
			t.Append([]string{r.Domain, r.Email, r.Name, r.Position, strconv.Itoa(r.Score), r.Status})
		}
		t.Render()
		return nil
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `tomba-algolia %s — find the emails of sites running Algolia search

USAGE
  tomba-algolia [flags] <domain> [domain...]
  echo <domain> | tomba-algolia [flags]

It confirms each domain runs Algolia (via Tomba /technology), then returns the
emails found on it (via Tomba /domain-search). Domains not running Algolia are
skipped unless you pass --all.

FLAGS
  --limit N    emails per domain (snapped to 5, 10, 50, 100; default 10)
  --all        skip the Algolia detection gate
  --json       output as JSON
  --csv        output as CSV
  --version    print version

EXAMPLES
  tomba-algolia vercel.com
  tomba-algolia --limit 50 vercel.com
  cat domains.txt | tomba-algolia --csv > algolia-customers.csv

ENVIRONMENT
  TOMBA_KEY     your Tomba API key   (https://app.tomba.io/auth/register)
  TOMBA_SECRET  your Tomba API secret
`, version)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %s\n", err)
	os.Exit(1)
}
