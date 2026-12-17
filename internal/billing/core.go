package billing

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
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
const MaxMinor int64 = (math.MaxInt64 - 6) / (200 * 12)

var (
	ErrDates = errors.New("请检查购买日和到期日，购买日不得晚于到期日")
	ErrZone  = errors.New("无法识别账单时区，请使用有效的地区时区或 UTC")
	ErrPrice = errors.New("请检查金额、币种和周期。金额须为非负十进制数且符合币种精度")

	zoneName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`)
	credentials = regexp.MustCompile(`(?i)(password|passwd|passphrase|bearer|token|secret|private[ _-]?key|api[ _-]?key|ssh-|gh[pousr]_|github_pat_|AKIA[0-9a-z]{16}|sk-[a-z0-9]{12}|[a-zA-Z0-9]{32,}|密码|口令|密钥|凭据|令牌|私钥)`)
	decimals    = regexp.MustCompile(`^[0-9]+([.][0-9]+)?$`)
	billDigits  = currencyDigits()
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
func ValidLabel(v string) bool {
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
func ZoneSyntax(zone string) bool { return len(zone) <= 64 && zoneName.MatchString(zone) }
func Location(zone string) (*time.Location, error) {
	if !ZoneSyntax(zone) || zone == "Local" {
		return nil, ErrZone
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return nil, ErrZone
	}
	return loc, nil
}
func Date(v string) (time.Time, error) {
	d, e := time.Parse("2006-01-02", v)
	if e != nil || d.Year() < 1 || len(v) != 10 {
		return time.Time{}, ErrDates
	}
	return d, nil
}
func CivilDays(due time.Time, now time.Time, loc *time.Location) int {
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return int((due.Unix() - today.Unix()) / 86400)
}
func NextDate(date string, months int) string {
	due, e := Date(date)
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
func Minor(s, code string) (int64, error) {
	n, ok := billDigits[code]
	if !ok || len(s) > 24 || !decimals.MatchString(s) {
		return 0, ErrPrice
	}
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > n {
		return 0, ErrPrice
	}
	a, e := strconv.ParseInt(whole+frac+strings.Repeat("0", n-len(frac)), 10, 64)
	if e != nil || a > MaxMinor {
		return 0, ErrPrice
	}
	return a, nil
}
func Text(v int64, code string) string {
	n := billDigits[code]
	if n == 0 {
		return strconv.FormatInt(v, 10)
	}
	s := fmt.Sprintf("%0*d", n+1, v)
	return s[:len(s)-n] + "." + s[len(s)-n:]
}

func Digits() map[string]int    { return maps.Clone(billDigits) }
func Supports(code string) bool { _, ok := billDigits[code]; return ok }
