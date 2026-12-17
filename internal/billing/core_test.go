package billing

import (
	"testing"
)

func TestTerms(t *testing.T) {
	if NextDate("2028-01-31", 1) != "2028-02-29" || NextDate("2028-02-29", 12) != "2029-02-28" {
		t.Fatal("date drift")
	}
	digits := Digits()
	digits["USD"] = 0
	if n, e := Minor("0.01", "USD"); e != nil || n != 1 || Text(n, "USD") != "0.01" {
		t.Fatal(n, e)
	}
	if _, e := Minor("1.01", "JPY"); e != ErrPrice {
		t.Fatal(e)
	}
}
