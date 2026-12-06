package login

import "sort"

var registry = map[string]Site{}

// register adds a site; each site file calls it from init.
func register(s Site) { registry[s.Name] = s }

// Sites returns every site, Outlook first: the others read their
// verification e-mails there.
func Sites() []Site {
	var out []Site
	for _, s := range registry {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Name == "outlook") != (out[j].Name == "outlook") {
			return out[i].Name == "outlook"
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Get returns one site by name.
func Get(name string) (Site, bool) {
	s, ok := registry[name]
	return s, ok
}
