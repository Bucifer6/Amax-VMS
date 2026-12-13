package api

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	// routeLine matches a route registered in Handler, with the role it
	// needs when it goes through s.require.
	routeLine = regexp.MustCompile(`mux\.Handle(?:Func)?\("([A-Z]+) (/api/v1/[^"]*)",\s*(?:s\.require\((\w+),)?`)
	// docPath matches a documented route in a table's first cell, such as
	// "GET /api/v1/cameras/{id}" or "GET/PUT /api/v1/mail".
	docPath = regexp.MustCompile("`((?:[A-Z]+/)*[A-Z]+) (/api/v1/[^`?\\s]*)")
	// pathParam is a {name} in a path, which may be named differently in
	// the README.
	pathParam = regexp.MustCompile(`\{[^}]*\}`)
)

// Every route the server answers must be in a README API table with the
// role it really needs, and every route in the tables must exist, so
// integrators have a contract and a change of role shows in review.
func TestEveryRouteIsInTheReadme(t *testing.T) {
	code, err := os.ReadFile("api.go")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	key := func(method, path string) string { return method + " " + pathParam.ReplaceAllString(path, "{}") }

	documented := map[string][]string{} // route to the roles its rows give
	for _, line := range strings.Split(string(readme), "\n") {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), "|")
		if len(cells) < 3 {
			continue
		}
		role := strings.TrimSpace(cells[1])
		for _, m := range docPath.FindAllStringSubmatch(cells[0], -1) {
			for _, method := range strings.Split(m[1], "/") {
				k := key(method, m[2])
				documented[k] = append(documented[k], role)
			}
		}
	}

	routes := map[string]bool{}
	for _, m := range routeLine.FindAllStringSubmatch(string(code), -1) {
		k, role := key(m[1], m[2]), m[3]
		if role == "" {
			role = "none"
		}
		routes[k] = true
		roles, ok := documented[k]
		switch {
		case !ok:
			t.Errorf("%s (%s) is not in a README API table", k, role)
		case !slices.Contains(roles, role):
			t.Errorf("%s needs %s but the README says %s", k, role, strings.Join(roles, ", "))
		}
	}
	if len(routes) < 100 {
		t.Fatalf("found only %d routes in api.go; has the way routes are registered changed?", len(routes))
	}
	for k := range documented {
		if !routes[k] {
			t.Errorf("the README documents %s, which the server doesn't answer", k)
		}
	}
}
