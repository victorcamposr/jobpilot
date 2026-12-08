package store

import (
	"strings"
)

// companyEdge are words that name the kind of company page rather than the
// company: "Grupo QuintoAndar" and "QuintoAndar", "Turing.com" and
// "Turing", "Inter Carreiras" and "Inter".
var (
	companyLead  = map[string]bool{"grupo": true, "group": true}
	companyTrail = map[string]bool{"grupo": true, "group": true, "com": true, "io": true, "careers": true, "carreiras": true}
)

// CompanyKey normalizes a company name so the spellings of one employer
// compare equal: lowercase, accents and punctuation gone, "&" read as "and",
// the legal suffix (Inc, Ltda, S.A.) and a recruiter after " | " dropped,
// then only letters and digits ("CI&T" and "Ciandt" give "ciandt"). A job
// board posting for many employers (Jobgether, Jobbol) is one company.
func CompanyKey(company string) string {
	if i := strings.Index(company, " | "); i > 0 {
		company = company[:i]
	}
	c := fold(strings.ReplaceAll(company, "&", " and "))
	for {
		n := strings.TrimSpace(companySuffix.ReplaceAllString(c, ""))
		words := strings.Fields(n)
		for len(words) > 1 && companyLead[words[0]] {
			words = words[1:]
		}
		for len(words) > 1 && companyTrail[words[len(words)-1]] {
			words = words[:len(words)-1]
		}
		n = strings.Join(words, " ")
		if n == c {
			break
		}
		c = n
	}
	return strings.ReplaceAll(c, " ", "")
}
