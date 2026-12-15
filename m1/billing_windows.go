package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/currency"
)

// Money only crosses the WebView boundary as decimal text. This cap also
// bounds the sum of 200 annualized monthly prices, including rounding.
const maxBillMinor int64 = (math.MaxInt64 - 6) / (200 * 12)

var (
	badBill      = errors.New("请核对账单字段。仅填写服务商、机房和线路等信息，勿输入凭据")
	badDates     = errors.New("请检查购买日和到期日，购买日不得晚于到期日")
	badZone      = errors.New("无法识别账单时区，请使用有效的地区时区或 UTC")
	badPrice     = errors.New("请检查金额、币种和周期。金额须为非负十进制数且符合币种精度")
	billConflict = errors.New("档案或账单已更改，请刷新后重试")
	zoneName     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`)
	credentials  = regexp.MustCompile(`(?i)(password|passwd|passphrase|bearer|token|secret|private[ _-]?key|api[ _-]?key|ssh-|gh[pousr]_|github_pat_|AKIA[0-9a-z]{16}|sk-[a-z0-9]{12}|[a-zA-Z0-9]{32,}|密码|口令|密钥|凭据|令牌|私钥)`)
	decimals     = regexp.MustCompile(`^[0-9]+([.][0-9]+)?$`)
	billDigits   = currencyDigits()
)

func currencyDigits() map[string]int {
	out := map[string]int{}
	for _, code := range strings.Fields("USD CNY EUR GBP JPY HKD SGD TWD KRW CAD AUD NZD CHF INR IDR MYR THB VND PHP BDT PKR KWD BHD OMR JOD TND SAR AED QAR ILS TRY RUB UAH PLN CZK DKK ISK HUF SEK NOK RON BGN BRL MXN CLP ARS COP ZAR EGP") {
		unit, e := currency.ParseISO(code)
		if e == nil {
			n, _ := currency.Standard.Rounding(unit)
			out[code] = n
		}
	}
	return out
}
func billLabel(v string) bool {
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > 64 || strings.TrimSpace(v) != v || credentials.MatchString(v) {
		return false
	}
	for _, r := range v {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._+,-()/&·（）－，、", r) {
			return false
		}
	}
	return true
}
func billLocation(zone string) (*time.Location, error) {
	if len(zone) > 64 || !zoneName.MatchString(zone) || zone == "Local" {
		return nil, badZone
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return nil, badZone
	}
	return loc, nil
}
func billDate(v string) (time.Time, error) {
	d, e := time.Parse("2006-01-02", v)
	if e != nil || d.Year() < 1 || len(v) != 10 {
		return time.Time{}, badDates
	}
	return d, nil
}
func civilDays(due time.Time, now time.Time, loc *time.Location) int {
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return int((due.Unix() - today.Unix()) / 86400)
}
func nextBillDate(date string, months int) string {
	due, e := billDate(date)
	if e != nil || (months != 1 && months != 3 && months != 12) {
		return ""
	}
	first := time.Date(due.Year(), due.Month()+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	if first.Year() > 9999 {
		return ""
	}
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(last, due.Day())-1).Format("2006-01-02")
}
func priceMinor(s, code string) (int64, error) {
	n, ok := billDigits[code]
	if !ok || len(s) > 24 || !decimals.MatchString(s) {
		return 0, badPrice
	}
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > n {
		return 0, badPrice
	}
	a, e := strconv.ParseInt(whole+frac+strings.Repeat("0", n-len(frac)), 10, 64)
	if e != nil || a > maxBillMinor {
		return 0, badPrice
	}
	return a, nil
}
func priceText(v int64, code string) string {
	n := billDigits[code]
	if n == 0 {
		return strconv.FormatInt(v, 10)
	}
	s := fmt.Sprintf("%0*d", n+1, v)
	return s[:len(s)-n] + "." + s[len(s)-n:]
}

type billRecord struct {
	Provider, Region, Route, Purchase, Due, Zone, Currency string
	Months                                                 int
	Known, Review                                          bool
	Minor                                                  int64
	Stage                                                  int
}

func (r billRecord) validate() error {
	if !billLabel(r.Provider) || !billLabel(r.Region) || !billLabel(r.Route) || r.Stage < 0 || r.Stage > 6 {
		return badBill
	}
	if _, e := billDate(r.Due); e != nil {
		return badDates
	}
	if r.Purchase != "" {
		if _, e := billDate(r.Purchase); e != nil || r.Purchase > r.Due {
			return badDates
		}
	}
	if _, e := billLocation(r.Zone); e != nil {
		return badZone
	}
	if r.Months != 1 && r.Months != 3 && r.Months != 12 {
		return badPrice
	}
	_, ok := billDigits[r.Currency]
	if r.Known && (!ok || r.Minor < 0 || r.Minor > maxBillMinor) || !r.Known && (r.Minor != 0 || r.Currency != "") {
		return badPrice
	}
	return nil
}
func (r *billRecord) UnmarshalJSON(raw []byte) error {
	type record billRecord
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode((*record)(r)) != nil {
		return badBill
	}
	return nil
}
func validBills(hosts []saved, bills map[string]billRecord) bool {
	if len(bills) > 200 || len(bills) > len(hosts) {
		return false
	}
	for id, r := range bills {
		if !idPattern.MatchString(id) || !slices.ContainsFunc(hosts, func(h saved) bool { return h.ID == id }) {
			return false
		}
		// Unknown time zones from older installations remain editable, with
		// countdowns suspended. Invalid financial data must still fail closed.
		if len(r.Zone) > 64 || !zoneName.MatchString(r.Zone) {
			return false
		}
		r.Zone = "UTC"
		if r.validate() != nil {
			return false
		}
	}
	return true
}

// Decode exact, unique field names. Derived data, revision and reminder
// state never come from a client-supplied struct.
func decodeBill(raw string) (billRecord, error) {
	var r billRecord
	if len(raw) > 4096 || !utf8.ValidString(raw) {
		return r, badBill
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	if tok, e := dec.Token(); e != nil || tok != json.Delim('{') {
		return r, badBill
	}
	var amount string
	fields := map[string]*string{"Provider": &r.Provider, "Region": &r.Region, "Route": &r.Route, "Purchase": &r.Purchase, "Due": &r.Due, "Zone": &r.Zone, "Currency": &r.Currency, "Amount": &amount}
	for dec.More() {
		tok, e := dec.Token()
		key, ok := tok.(string)
		if e != nil || !ok {
			return r, badBill
		}
		if key == "Months" && r.Months == 0 {
			if dec.Decode(&r.Months) != nil || r.Months == 0 {
				return r, badPrice
			}
			continue
		}
		dest := fields[key]
		if dest == nil {
			return r, badBill
		}
		token, e := dec.Token()
		str, ok := token.(string)
		if e != nil || !ok {
			return r, badBill
		}
		*dest = str
		delete(fields, key)
	}
	if tok, e := dec.Token(); e != nil || tok != json.Delim('}') {
		return r, badBill
	}
	if _, e := dec.Token(); e != io.EOF {
		return r, badBill
	}
	if r.Months == 0 {
		r.Months = 1
	}
	if amount != "" {
		m, e := priceMinor(amount, r.Currency)
		if e != nil {
			return r, e
		}
		r.Minor = m
		r.Known = true
	}
	return r, r.validate()
}

// Higher stages subsume earlier reminders, including days missed while locked.
func billStage(days int) int {
	for i, n := range []int{-1, 0, 1, 3, 7, 30} {
		if days <= n {
			return 6 - i
		}
	}
	return 0
}

type BillView struct {
	ID, Provider, Region, Route, Purchase, Due, Zone, Currency, Amount, Next string
	Months, Days, Stage                                                      int
	Review, UnknownZone                                                      bool
}
type CurrencyTotal struct {
	Currency, Monthly, Annual, Due, Overdue string
	Count                                   int
}
type amounts struct {
	annual, due, overdue int64
	count                int
}

func (a *amounts) add(r billRecord, days int, month string) {
	a.count++
	a.annual += r.Minor * int64(12/r.Months)
	if days < 0 {
		a.overdue += r.Minor
	} else if strings.HasPrefix(r.Due, month+"-") {
		a.due += r.Minor
	}
}
func (a amounts) total(code string) CurrencyTotal {
	return CurrencyTotal{code, priceText((a.annual+6)/12, code), priceText(a.annual, code), priceText(a.due, code), priceText(a.overdue, code), a.count}
}
