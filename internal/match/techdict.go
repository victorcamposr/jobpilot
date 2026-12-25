package match

import (
	"regexp"
	"strings"
	"unicode"
)

// Tech is a technology the matcher looks for in job postings. Any term found
// in a job and missing from the profile is a gap.
type Tech struct {
	Name    string
	Aliases []string
	// CaseSensitive terms are also common words in lower case ("helm",
	// "rest", "lambda") and only count when written as a proper name.
	CaseSensitive bool
}

// TechDict is the curated list of technologies. Go itself is detected
// separately (see HasGo), because "go" is an English and Portuguese word.
var TechDict = []Tech{
	// Languages
	{Name: "Go", Aliases: []string{"Golang"}},
	{Name: "Python"},
	{Name: "Java", CaseSensitive: true},
	{Name: "Kotlin"},
	{Name: "Rust", CaseSensitive: true},
	{Name: "Node.js", Aliases: []string{"NodeJS", "Node"}, CaseSensitive: true},
	{Name: "TypeScript"},
	{Name: "JavaScript"},
	{Name: "Elixir"},
	{Name: "Scala", CaseSensitive: true},
	{Name: "Ruby", CaseSensitive: true},
	{Name: "PHP"},
	{Name: "C#", Aliases: []string{".NET", "dotnet"}},
	{Name: "C++"},

	// APIs and protocols
	{Name: "gRPC"},
	{Name: "Protobuf", Aliases: []string{"Protocol Buffers"}},
	{Name: "REST", Aliases: []string{"RESTful"}, CaseSensitive: true},
	{Name: "GraphQL"},
	{Name: "WebSockets", Aliases: []string{"WebSocket"}},
	{Name: "OAuth", Aliases: []string{"OAuth2", "OIDC", "OpenID Connect"}},

	// Data stores
	{Name: "SQL", CaseSensitive: true},
	{Name: "PostgreSQL", Aliases: []string{"Postgres"}},
	{Name: "MySQL", Aliases: []string{"MariaDB"}},
	{Name: "MongoDB", Aliases: []string{"Mongo"}, CaseSensitive: true},
	{Name: "Redis"},
	{Name: "DynamoDB"},
	{Name: "Cassandra", Aliases: []string{"ScyllaDB"}},
	{Name: "Elasticsearch", Aliases: []string{"OpenSearch", "Elastic Search"}},
	{Name: "NoSQL"},
	{Name: "ClickHouse"},
	{Name: "BigQuery"},

	// Messaging
	{Name: "Kafka"},
	{Name: "RabbitMQ"},
	{Name: "SQS", CaseSensitive: true},
	{Name: "SNS", CaseSensitive: true},
	{Name: "NATS", CaseSensitive: true},
	{Name: "Pub/Sub", Aliases: []string{"PubSub"}},

	// Cloud and infrastructure
	{Name: "AWS", Aliases: []string{"Amazon Web Services"}},
	{Name: "GCP", Aliases: []string{"Google Cloud"}},
	{Name: "Azure", CaseSensitive: true},
	{Name: "Docker"},
	{Name: "Kubernetes", Aliases: []string{"k8s", "EKS", "GKE", "AKS"}},
	{Name: "Helm", CaseSensitive: true},
	{Name: "Terraform"},
	{Name: "Serverless", Aliases: []string{"AWS Lambda"}},
	{Name: "Linux"},
	{Name: "Istio", Aliases: []string{"service mesh"}},
	{Name: "ArgoCD", Aliases: []string{"Argo CD"}},

	// Delivery and observability
	{Name: "CI/CD", Aliases: []string{"CI / CD", "continuous integration", "GitHub Actions", "GitLab CI", "Jenkins"}},
	{Name: "Prometheus"},
	{Name: "Grafana"},
	{Name: "OpenTelemetry", Aliases: []string{"OTel"}},
	{Name: "Datadog"},
	{Name: "New Relic", Aliases: []string{"NewRelic"}},

	// Practices and architecture
	{Name: "Microservices", Aliases: []string{"microsserviços", "microserviços", "micro-services", "microservice"}},
	{Name: "Event-driven", Aliases: []string{"event driven", "orientada a eventos", "event sourcing"}},
	{Name: "Distributed systems", Aliases: []string{"sistemas distribuídos", "distributed system"}},
	{Name: "DDD", Aliases: []string{"Domain-Driven Design", "Domain Driven Design"}},
	{Name: "Clean Architecture", Aliases: []string{"arquitetura limpa", "hexagonal architecture", "arquitetura hexagonal"}},
	{Name: "TDD", Aliases: []string{"test-driven development", "test driven development"}},
	{Name: "SOLID", CaseSensitive: true},
	{Name: "Concurrency", Aliases: []string{"concorrência", "goroutines"}},

	// Quality practices. A job that asks for automated tests asks for both
	// kinds of test, so the generic wording names both.
	{Name: "Unit testing", Aliases: []string{"unit test", "unit testing", "testes unitários", "teste unitário", "testes de unidade",
		"pruebas unitarias", "automated test", "automated testing", "test automation", "testes automatizados", "teste automatizado",
		"testes automáticos", "pruebas automatizadas"}},
	{Name: "Integration testing", Aliases: []string{"integration test", "testes de integração", "teste de integração",
		"pruebas de integración", "Testcontainers", "automated test", "automated testing", "test automation", "testes automatizados",
		"teste automatizado", "testes automáticos", "pruebas automatizadas"}},
	{Name: "Code review", Aliases: []string{"code reviews", "revisão de código", "revisões de código", "revisar código",
		"revisión de código"}},
}

// term matches one technology in text.
type term struct {
	name string
	res  []*regexp.Regexp
	// must holds, for each of res, a lower-case word every match contains:
	// a plain search for it spares most of the regular expressions.
	must []string
	isGo bool
}

// boundary characters: a term must not touch a letter, a digit or one of the
// characters that extend tech names (C#, C++, Node.js).
const wordChar = `\p{L}\p{N}_#+`

func newTerm(name string, aliases []string, caseSensitive bool) term {
	t := term{name: name}
	if strings.EqualFold(name, "go") || strings.EqualFold(name, "golang") {
		t.isGo = true
		return t
	}
	for _, a := range append([]string{name}, aliases...) {
		if strings.EqualFold(a, "go") || strings.EqualFold(a, "golang") {
			t.isGo = true
			continue
		}
		flags := "(?i)"
		// Short terms are acronyms or common words in another case.
		if caseSensitive || len([]rune(a)) <= 2 {
			flags = ""
		}
		pat := regexp.QuoteMeta(a)
		pat = strings.ReplaceAll(pat, `\ `, `[\s-]+`)
		pat = strings.ReplaceAll(pat, " ", `[\s-]+`)
		if flags != "" && pluralizable(a) {
			pat += "s?" // "code reviews", "webhooks"
		}
		re := regexp.MustCompile(flags + `(?:^|[^` + wordChar + `])(` + pat + `)(?:$|[^` + wordChar + `])`)
		t.res = append(t.res, re)
		t.must = append(t.must, longestWord(a))
	}
	return t
}

// pluralizable reports whether a case-insensitive alias also matches with a
// plural "s": four letters or more, ending in a lower-case letter other
// than "s" ("code review", "webhook"; not "SQL", "Redis").
func pluralizable(a string) bool {
	r := []rune(a)
	if len(r) < 4 {
		return false
	}
	last := r[len(r)-1]
	return unicode.IsLower(last) && last != 's'
}

// longestWord returns the longest word of an alias, in lower case.
func longestWord(alias string) string {
	best := ""
	for _, w := range strings.FieldsFunc(strings.ToLower(alias), func(r rune) bool { return r == ' ' || r == '-' }) {
		if len(w) > len(best) {
			best = w
		}
	}
	return best
}

func (t term) in(text string) bool { return t.inFolded(text, strings.ToLower(text)) }

// inFolded is in for a caller that already has text in lower case.
func (t term) inFolded(text, lower string) bool {
	if t.isGo {
		ok, _ := goIn(text)
		return ok
	}
	for i, re := range t.res {
		if strings.Contains(lower, t.must[i]) && re.MatchString(text) {
			return true
		}
	}
	return false
}
