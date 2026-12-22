package domain

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/trade-promotion-management-system/internal/platform/fault"
	"zenvosoft.com/trade-promotion-management-system/internal/platform/store"
)

// maxProblems limits the list of mistakes shown for one file.
const maxProblems = 12

// SalesRow is one line of weekly sales as it arrives.
type SalesRow struct {
	Customer string  `json:"customer"`
	Product  string  `json:"product"`
	Week     string  `json:"week"` // any day of the week, YYYY-MM-DD
	Units    float64 `json:"units"`
}

// ParseSales reads a CSV file with the columns customer, product, week and units.
// Comma, semicolon and tab are accepted. Every mistake is reported with its line.
func ParseSales(raw []byte) ([]SalesRow, error) {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(string(raw), "\ufeff"))
	if strings.TrimSpace(text) == "" {
		return nil, fault.Invalid("file", "The file is empty.")
	}
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	switch {
	case strings.Contains(first, ";"):
		r.Comma = ';'
	case strings.Contains(first, "\t"):
		r.Comma = '\t'
	}
	head, err := r.Read()
	if err != nil {
		return nil, fault.Invalid("file", "The file is not a CSV file: %v", err)
	}
	at := make(map[string]int)
	for i, name := range head {
		at[strings.ToLower(strings.TrimSpace(name))] = i
	}
	for _, need := range []string{"customer", "product", "week", "units"} {
		if _, found := at[need]; !found {
			return nil, fault.Invalid("file", "The first line must name the columns customer, product, week and units. \"%s\" is missing.", need)
		}
	}
	var out []SalesRow
	var problems []string
	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fault.Invalid("file", "The file is not a CSV file: %v", err)
		}
		line, _ := r.FieldPos(0)
		get := func(name string) string {
			if at[name] < len(record) {
				return strings.TrimSpace(record[at[name]])
			}
			return ""
		}
		units, err := strconv.ParseFloat(strings.ReplaceAll(get("units"), ",", "."), 64)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Line %d: \"%s\" is not a number.", line, get("units")))
			continue
		}
		out = append(out, SalesRow{Customer: get("customer"), Product: get("product"), Week: get("week"), Units: units})
	}
	if len(problems) > 0 {
		return nil, tooManyProblems(problems)
	}
	if len(out) == 0 {
		return nil, fault.Invalid("file", "The file has no lines below the column names.")
	}
	return out, nil
}

func tooManyProblems(problems []string) error {
	rest := ""
	if len(problems) > maxProblems {
		rest = fmt.Sprintf(" And %d more.", len(problems)-maxProblems)
		problems = problems[:maxProblems]
	}
	return fault.Invalid("file", "Nothing was saved. %s%s", strings.Join(problems, " "), rest)
}

// ImportResult counts what an import did.
type ImportResult struct {
	Added   int `json:"added"`
	Changed int `json:"changed"`
	Same    int `json:"unchanged"`
}

// ImportSales stores weekly sales. A week that is already known is replaced, so
// that a corrected file can be sent again. One wrong line stops the whole file.
func (s *Service) ImportSales(actor, source string, rows []SalesRow) (ImportResult, error) {
	var res ImportResult
	if len(rows) == 0 || len(rows) > 200_000 {
		return res, fault.Invalid("file", "Send 1 to 200000 lines at a time.")
	}
	type key struct {
		customer, product int64
		week              string
	}
	err := s.db.Update(func(tx *store.Tx) error {
		customers, products := make(map[string]int64), make(map[string]int64)
		for _, c := range s.customers.List(tx, nil) {
			customers[c.Code] = c.ID
		}
		for _, p := range s.products.List(tx, nil) {
			products[p.Code] = p.ID
		}
		known := make(map[key]Week)
		for _, w := range s.weeks.List(tx, nil) {
			known[key{w.CustomerID, w.ProductID, weekKey(w.Start)}] = w
		}
		seen, problems := make(map[key]bool), []string(nil)
		next := Monday(Today()).AddDate(0, 0, 7)
		for n, r := range rows {
			fail := func(format string, args ...any) {
				problems = append(problems, fmt.Sprintf("Row %d: ", n+1)+fmt.Sprintf(format, args...))
			}
			customer, product := customers[code(r.Customer)], products[code(r.Product)]
			start, err := time.ParseInLocation("2006-01-02", r.Week, time.Local)
			switch {
			case customer == 0:
				fail("unknown customer \"%s\".", r.Customer)
				continue
			case product == 0:
				fail("unknown product \"%s\".", r.Product)
				continue
			case err != nil:
				fail("\"%s\" is not a date like 2026-03-30.", r.Week)
				continue
			case math.IsNaN(r.Units) || r.Units < 0 || r.Units > 1e9:
				fail("units must be between 0 and 1000000000.")
				continue
			}
			start = Monday(start)
			if !start.Before(next) {
				fail("the week of %s has not begun.", day(start))
				continue
			}
			k := key{customer, product, weekKey(start)}
			if seen[k] {
				fail("%s, %s and the week of %s are in the file twice.", code(r.Customer), code(r.Product), day(start))
				continue
			}
			seen[k] = true
			if len(problems) > 0 {
				continue
			}
			w, found := known[k]
			switch {
			case !found:
				res.Added++
				err = s.weeks.Insert(tx, &Week{CustomerID: customer, ProductID: product, Start: start, Units: r.Units})
			case w.Units != r.Units:
				res.Changed++
				w.Units = r.Units
				err = s.weeks.Update(tx, &w)
			default:
				res.Same++
			}
			if err != nil {
				return err
			}
		}
		if len(problems) > 0 {
			return tooManyProblems(problems)
		}
		return s.audit.Add(tx, actor, "imported", "sales", 0, fmt.Sprintf("%s: %d weeks added, %d changed, %d unchanged", source, res.Added, res.Changed, res.Same))
	})
	return res, err
}

// overlap counts the days of the week starting on monday that lie in from..to.
func overlap(monday, from, to time.Time) int {
	n := 0
	for i := 0; i < 7; i++ {
		d := monday.AddDate(0, 0, i)
		if !d.Before(from) && !d.After(to) {
			n++
		}
	}
	return n
}

func anyOverlap(monday time.Time, list []Promotion) bool {
	for _, p := range list {
		if overlap(monday, p.From, p.To) > 0 {
			return true
		}
	}
	return false
}

// Baseline is what a product sells per week when nothing special happens.
type Baseline struct {
	Units   float64
	Weeks   int // weeks it is based on
	Skipped int // weeks left out because of another promotion
	Missing int // weeks without a number
	OK      bool
}

// baseline is the average of the weeks before a start date. Weeks touched by
// another promotion of the product are left out, because they would make the
// normal sales look too high. It looks back over BaseWeeks weeks.
func (k *book) baseline(customer, product int64, start time.Time, except int64) Baseline {
	rules, units := k.rules, k.series(customer, product)
	others := k.promoted(customer, product, except)
	var b Baseline
	sum := 0.0
	for i := 1; i <= int(rules.BaseWeeks); i++ {
		monday := Monday(start).AddDate(0, 0, -7*i)
		if anyOverlap(monday, others) {
			b.Skipped++
			continue
		}
		u, found := units[weekKey(monday)]
		if !found {
			b.Missing++
			continue
		}
		b.Weeks++
		sum += u
	}
	if b.Weeks > 0 {
		b.Units = sum / float64(b.Weeks)
	}
	b.OK = b.Weeks >= int(rules.MinWeeks) && b.Units > 0
	return b
}

// SeriesPoint is one week on the sales page.
type SeriesPoint struct {
	Start     time.Time
	Units     float64
	Known     bool
	Promotion Promotion // ID 0 = none
}

// SalesSeries returns the last weeks of a product at a customer, oldest first,
// with the baseline for a promotion that would start next week.
func (s *Service) SalesSeries(customer, product int64, count int) (points []SeriesPoint, base Baseline, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		k := s.open(tx)
		units, promos := k.series(customer, product), k.promoted(customer, product, 0)
		last := Monday(Today())
		for i := count - 1; i >= 0; i-- {
			p := SeriesPoint{Start: last.AddDate(0, 0, -7*i)}
			p.Units, p.Known = units[weekKey(p.Start)]
			for _, x := range promos {
				if overlap(p.Start, x.From, x.To) > 0 {
					p.Promotion = x
				}
			}
			points = append(points, p)
		}
		base = k.baseline(customer, product, last.AddDate(0, 0, 7), 0)
		return nil
	})
	return points, base, err
}

// Coverage is the state of the sales data of one customer.
type Coverage struct {
	Customer Customer
	Products int
	Weeks    int
	Latest   time.Time
}

// SalesCoverage shows for every active customer how far the sales data goes.
func (s *Service) SalesCoverage() ([]Coverage, error) {
	var out []Coverage
	err := s.db.View(func(tx *store.Tx) error {
		products, weeks, latest := map[int64]map[int64]bool{}, map[int64]map[string]bool{}, map[int64]time.Time{}
		for _, w := range s.weeks.List(tx, nil) {
			if products[w.CustomerID] == nil {
				products[w.CustomerID], weeks[w.CustomerID] = map[int64]bool{}, map[string]bool{}
			}
			products[w.CustomerID][w.ProductID] = true
			weeks[w.CustomerID][weekKey(w.Start)] = true
			if w.Start.After(latest[w.CustomerID]) {
				latest[w.CustomerID] = w.Start
			}
		}
		for _, c := range s.customers.List(tx, func(c Customer) bool { return c.Active }) {
			out = append(out, Coverage{Customer: c, Products: len(products[c.ID]), Weeks: len(weeks[c.ID]), Latest: latest[c.ID]})
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Customer.Code < out[b].Customer.Code })
	return out, err
}
