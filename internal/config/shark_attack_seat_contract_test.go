package config

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// B135: a duty given to a seat with no persona can never be dispatched, and a
// stale project roster must not silently drop a seat.

type councilSeat struct {
	ID      string `yaml:"id"`
	Role    string `yaml:"role"`
	Persona string `yaml:"persona"`
}

func councilSeats(t *testing.T) []councilSeat {
	t.Helper()
	var roster struct {
		Members []councilSeat `yaml:"members"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(readCouncilFile(t, "context", "roster-schema.yaml")), &roster))
	require.NotEmpty(t, roster.Members)
	return roster.Members
}

func assertSeatDispatchable(t *testing.T, seat councilSeat) {
	t.Helper()
	if !assert.NotEmptyf(t, seat.Persona, "seat %q is given a duty but has no persona", seat.ID) {
		return
	}
	assert.FileExists(t, filepath.Join(findRepoRootForAudit(t),
		"internal", "sharkdata", "default_data", "agents", seat.Persona+".md"))
}

func TestB135_SprintCeremonySeatsHavePersonas(t *testing.T) {
	ceremonies := section(t, readCouncilFile(t, "workflows", "council.md"), "## Sprint ceremonies")

	named := 0
	for _, seat := range councilSeats(t) {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(seat.ID) + `\b`).MatchString(ceremonies) {
			named++
			assertSeatDispatchable(t, seat)
		}
	}
	assert.NotZero(t, named, "sprint ceremonies must name the seats that run them")
}

func TestB135_StandingRolesHavePersonas(t *testing.T) {
	table := section(t, readCouncilFile(t, "context", "authority.md"), "## Category → standing role")
	rows := regexp.MustCompile("(?m)^\\| `([a-z]+)` \\| ([^|]+) \\|$").FindAllStringSubmatch(table, -1)
	require.Len(t, rows, 5, "every question category needs a standing role")

	byRole := map[string]councilSeat{}
	for _, seat := range councilSeats(t) {
		byRole[seat.Role] = seat
	}
	for _, row := range rows {
		seat, ok := byRole[strings.TrimSpace(row[2])]
		if assert.Truef(t, ok, "category %q names a role the roster doesn't seat: %q", row[1], row[2]) {
			assertSeatDispatchable(t, seat)
		}
	}
}

func TestB135_StaleRosterIsWarnedAbout(t *testing.T) {
	sites := map[string]string{
		"setup.md": section(t, readCouncilFile(t, "workflows", "setup.md"), "## Steps"),
		"deliberate.md": section(t, readCouncilFile(t, "workflows", "deliberate.md"),
			"## 5. Get the answers, separately"),
	}
	for name, body := range sites {
		assertContainsAll(t, flat(body), name+" stale-roster warning", []string{
			"`docs/council/roster.yaml`", "`shark-data/`", "`cx-designer`", "warn",
		})
	}
}
