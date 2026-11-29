package commands

// B093 plan assertion A1: runTdCreate and runTdUpdate behavior that the repair
// must preserve. Commands carry the production flag definitions.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const b093NoUpdateFlag = "at least one update flag is required (--title, --category, --severity, --effort-estimate, --description, --file, --size, or --tag)"

// b093Calls records the inputs the commands pass to the service.
type b093Calls struct {
	creates []services.CreateTechDebtInput
	updates []services.TechDebtUpdates
}

// b093Service injects a recording service that returns serviceErr, and detaches
// stdin so content resolution reads only --content.
func b093Service(t *testing.T, serviceErr error) *b093Calls {
	t.Helper()
	calls := &b093Calls{}
	item := &models.TechDebt{BaseEntity: models.BaseEntity{Key: "TD-001", Title: "Item"}, Status: "identified"}
	t.Cleanup(injectMockTdSvc(t, &MockTechDebtService{
		CreateTechDebtFunc: func(_ context.Context, input services.CreateTechDebtInput) (*models.TechDebt, bool, error) {
			calls.creates = append(calls.creates, input)
			return item, false, serviceErr
		},
		UpdateTechDebtFunc: func(_ context.Context, _ string, updates services.TechDebtUpdates) (*models.TechDebt, error) {
			calls.updates = append(calls.updates, updates)
			return item, serviceErr
		},
	}))
	null, err := os.Open(os.DevNull)
	require.NoError(t, err)
	stdin, config := os.Stdin, *cli.GlobalConfig
	os.Stdin, cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = null, false, true
	t.Cleanup(func() {
		os.Stdin, cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = stdin, config.JSON, config.NoColor
		_ = null.Close()
	})
	return calls
}

// b093Command returns a command with the given registrar's flags parsed.
func b093Command(t *testing.T, register func(*cobra.Command), flags ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "test"}
	cmd.SetContext(context.Background())
	register(cmd)
	require.NoError(t, cmd.ParseFlags(flags))
	return cmd
}

func b093Ref[T any](value T) *T { return &value }

func b093CreateCases() map[string]struct {
	flags []string
	want  services.CreateTechDebtInput
} {
	defaults := services.CreateTechDebtInput{Title: "Item", Category: "code-quality", Severity: "medium", Tags: []string{}}
	all := services.CreateTechDebtInput{Title: "Item", Category: "testing", Severity: "high", EffortEstimate: "M",
		Description: "text", Force: true, Size: b093Ref(5), Tags: []string{"a", "b"}, Body: "body",
		FilePath: b093Ref("docs/x.md")}
	alias := func(path string) services.CreateTechDebtInput {
		input := defaults
		input.FilePath = &path
		return input
	}
	return map[string]struct {
		flags []string
		want  services.CreateTechDebtInput
	}{
		"defaults": {nil, defaults},
		"all": {[]string{"--category=testing", "--severity=high", "--effort-estimate=M", "--description=text",
			"--force", "--size=L", "--tag=a", "--tag=b", "--content=body", "--file=docs/x.md"}, all},
		"filename": {[]string{"--filename=docs/n.md"}, alias("docs/n.md")},
		"path":     {[]string{"--path=docs/p.md"}, alias("docs/p.md")},
	}
}

func TestB093A1CreateFlagMapping(t *testing.T) {
	for name, tc := range b093CreateCases() {
		t.Run(name, func(t *testing.T) {
			calls := b093Service(t, nil)
			cmd := b093Command(t, registerTdCreateFlags, tc.flags...)
			out := captureOutput(t, func() { require.NoError(t, runTdCreate(cmd, []string{"Item"})) })
			assert.Contains(t, string(out), "TD-001")
			assert.Equal(t, []services.CreateTechDebtInput{tc.want}, calls.creates)
		})
	}
}

func TestB093A1CreateErrors(t *testing.T) {
	calls := b093Service(t, errors.New("create refused"))
	_, sizeErr := models.ParseSize("bogus")
	require.Error(t, sizeErr)

	err := runTdCreate(b093Command(t, registerTdCreateFlags, "--size=bogus", "--content=body"), []string{"Item"})
	require.EqualError(t, err, "invalid --size value: "+sizeErr.Error())
	assert.Empty(t, calls.creates, "an invalid size is rejected before the service call")

	err = runTdCreate(b093Command(t, registerTdCreateFlags), []string{"Item"})
	require.EqualError(t, err, "create refused")
	assert.Len(t, calls.creates, 1)
}

func b093UpdateFlagCases() map[string]struct {
	flags []string
	want  services.TechDebtUpdates
} {
	path := func(value string) services.TechDebtUpdates { return services.TechDebtUpdates{FilePath: &value} }
	return map[string]struct {
		flags []string
		want  services.TechDebtUpdates
	}{
		"title":    {[]string{"--title=New"}, services.TechDebtUpdates{Title: b093Ref("New")}},
		"empty":    {[]string{"--title="}, services.TechDebtUpdates{Title: b093Ref("")}},
		"category": {[]string{"--category=testing"}, services.TechDebtUpdates{Category: b093Ref(models.TechDebtCategoryTesting)}},
		"severity": {[]string{"--severity=low"}, services.TechDebtUpdates{Severity: b093Ref(models.TechDebtSeverityLow)}},
		"effort":   {[]string{"--effort-estimate=XL"}, services.TechDebtUpdates{EffortEstimate: b093Ref("XL")}},
		"description": {[]string{"--description=text"},
			services.TechDebtUpdates{Description: b093Ref("text")}},
		"file":       {[]string{"--file=docs/f.md"}, path("docs/f.md")},
		"filename":   {[]string{"--filename=docs/n.md"}, path("docs/n.md")},
		"path":       {[]string{"--path=docs/p.md"}, path("docs/p.md")},
		"size":       {[]string{"--size=8"}, services.TechDebtUpdates{Size: b093Ref(8)}},
		"size_clear": {[]string{"--size=clear"}, services.TechDebtUpdates{ClearSize: true}},
		"tag":        {[]string{"--tag=a"}, services.TechDebtUpdates{Tags: []string{"a"}}},
	}
}

func TestB093A1UpdateFlagMapping(t *testing.T) {
	for name, tc := range b093UpdateFlagCases() {
		t.Run(name, func(t *testing.T) {
			calls := b093Service(t, nil)
			cmd := b093Command(t, registerTdUpdateFlags, tc.flags...)
			out := captureOutput(t, func() { require.NoError(t, runTdUpdate(cmd, []string{"TD-001"})) })
			assert.Equal(t, "✓ Updated tech-debt TD-001\n", string(out))
			assert.Equal(t, []services.TechDebtUpdates{tc.want}, calls.updates)
		})
	}
}

func TestB093A1UpdateFlagErrors(t *testing.T) {
	_, sizeErr := models.ParseSize("bogus")
	require.Error(t, sizeErr)
	cases := map[string]struct {
		flags   []string
		message string
	}{
		"no_flags":   {nil, b093NoUpdateFlag},
		"empty_file": {[]string{"--file="}, b093NoUpdateFlag},
		"empty_size": {[]string{"--size="}, b093NoUpdateFlag},
		"empty_tag":  {[]string{"--tag="}, b093NoUpdateFlag},
		// The size error is reported ahead of the no-flag error.
		"bad_size": {[]string{"--size=bogus"}, "invalid --size value: " + sizeErr.Error()},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			calls := b093Service(t, nil)
			err := runTdUpdate(b093Command(t, registerTdUpdateFlags, tc.flags...), []string{"TD-001"})
			require.EqualError(t, err, tc.message)
			assert.Empty(t, calls.updates)
		})
	}
}

func TestB093A1UpdateServiceErrorAndJSON(t *testing.T) {
	b093Service(t, errors.New("update refused"))
	err := runTdUpdate(b093Command(t, registerTdUpdateFlags, "--title=New"), []string{"TD-001"})
	require.EqualError(t, err, mapRepositoryError("tech-debt", "TD-001", errors.New("update refused")).Error())

	b093Service(t, nil)
	cli.GlobalConfig.JSON = true
	for name, run := range map[string]func() error{
		"update": func() error {
			return runTdUpdate(b093Command(t, registerTdUpdateFlags, "--title=New"), []string{"TD-001"})
		},
		"create": func() error { return runTdCreate(b093Command(t, registerTdCreateFlags), []string{"Item"}) },
	} {
		out := captureOutput(t, func() { require.NoError(t, run(), name) })
		assert.Contains(t, string(out), `"TD-001"`, name)
	}
}
