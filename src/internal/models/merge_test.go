package models

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func TestMergeRowsPrecedencePositionAndBackfill(t *testing.T) {
	rows := mergeRows([]Row{
		{ID: "same", Label: "Alias label", Efforts: []string{"low"}, Source: SourceAlias},
		{ID: "same", Source: SourceTool},
		{ID: "same", Default: true, Source: SourceDefinition},
		{ID: "other", Source: SourceDefinition},
	}, "")
	if len(rows) != 2 || rows[0].ID != "same" {
		t.Fatalf("first occurrence did not keep its position: %+v", rows)
	}
	row := rows[0]
	if row.Source != SourceTool || row.Label != "Alias label" || !reflect.DeepEqual(row.Efforts, []string{"low"}) || !row.Default {
		t.Errorf("merged row = %+v", row)
	}
}

func TestMergeRowsRankIsToolThenAliasThenDefinition(t *testing.T) {
	for _, test := range []struct {
		in   []string
		want string
	}{
		{[]string{SourceDefinition, SourceAlias}, SourceAlias},
		{[]string{SourceAlias, SourceDefinition}, SourceAlias},
		{[]string{SourceDefinition, SourceTool, SourceAlias}, SourceTool},
		{[]string{SourceAlias, SourceTool}, SourceTool},
	} {
		var in []Row
		for _, s := range test.in {
			in = append(in, Row{ID: "m", Source: s})
		}
		if got := mergeRows(in, ""); len(got) != 1 || got[0].Source != test.want {
			t.Errorf("%v merged to %+v, want source %s", test.in, got, test.want)
		}
	}
}

func TestMergeRowsAppendsUnlistedDefault(t *testing.T) {
	rows := mergeRows([]Row{{ID: "known", Source: SourceDefinition}}, "new-default")
	if len(rows) != 2 || rows[1].ID != "new-default" || !rows[1].Default || rows[1].Source != SourceTool {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestMergeRowsMarksAListedDefaultWithoutMovingIt(t *testing.T) {
	rows := mergeRows([]Row{{ID: "a", Source: SourceTool}, {ID: "b", Source: SourceTool}}, "b")
	if !reflect.DeepEqual(ids(rows), []string{"a", "b"}) || rows[0].Default || !rows[1].Default {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestMergeRowsDropsEmptyIDs(t *testing.T) {
	if rows := mergeRows([]Row{{ID: ""}, {ID: "a"}}, ""); len(rows) != 1 || rows[0].ID != "a" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestMergeAddsDefinitionModelsSortedAndUnique(t *testing.T) {
	def := &clis.Definition{
		Roles: map[string]clis.RoleEntry{
			"session": {Model: "z-model"},
			"worker":  {Model: "a-model"},
			"review":  {Model: "z-model"},
			"fast":    {}, // empty means the CLI's own default: no row
		},
		Can: clis.Can{Effort: []string{"low", "high"}},
	}
	rows := Merge(Found{}, def)
	if !reflect.DeepEqual(ids(rows), []string{"a-model", "z-model"}) {
		t.Fatalf("rows = %v, want one sorted row per distinct non-empty role model", ids(rows))
	}
	for _, row := range rows {
		if row.Source != SourceDefinition || row.Default || row.Label != row.ID || !reflect.DeepEqual(row.Efforts, []string{"low", "high"}) {
			t.Errorf("row = %+v", row)
		}
	}
}

func TestMergeKeepsDiscoveredRowsFirstAndInOrder(t *testing.T) {
	def := &clis.Definition{Roles: map[string]clis.RoleEntry{"worker": {Model: "0-definition"}}}
	found := Found{Models: []Row{{ID: "z-tool", Source: SourceTool}, {ID: "a-tool", Source: SourceTool}}}
	if got := ids(Merge(found, def)); !reflect.DeepEqual(got, []string{"z-tool", "a-tool", "0-definition"}) {
		t.Errorf("order = %v, want discovered rows in reader order, then definition-only rows", got)
	}
}

func TestMergeToolRowWinsOverTheDefinitionsAndFillsFromIt(t *testing.T) {
	def := &clis.Definition{Roles: map[string]clis.RoleEntry{"worker": {Model: "shared"}}, Can: clis.Can{Effort: []string{"low"}}}
	found := Found{Models: []Row{{ID: "shared", Label: "Shared", Source: SourceTool}}}
	rows := Merge(found, def)
	if len(rows) != 1 || rows[0].Source != SourceTool || rows[0].Label != "Shared" || !reflect.DeepEqual(rows[0].Efforts, []string{"low"}) {
		t.Errorf("rows = %+v", rows)
	}
}

func TestMergeDiscoveredEffortsBeatTheDefinitionsCanEffort(t *testing.T) {
	def := &clis.Definition{Can: clis.Can{Effort: []string{"low", "medium", "high"}}}
	found := Found{Models: []Row{
		{ID: "own", Efforts: []string{"high"}, Source: SourceTool},
		{ID: "bare", Source: SourceTool},
	}}
	rows := Merge(found, def)
	if !reflect.DeepEqual(rows[0].Efforts, []string{"high"}) || !reflect.DeepEqual(rows[1].Efforts, []string{"low", "medium", "high"}) {
		t.Errorf("rows = %+v", rows)
	}
}

func TestMergeWithoutAnyEffortsGivesAnEmptyArray(t *testing.T) {
	rows := Merge(Found{Models: []Row{{ID: "m", Source: SourceTool}}}, &clis.Definition{})
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if efforts, ok := decoded[0]["efforts"].([]any); !ok || len(efforts) != 0 {
		t.Fatalf("efforts = %#v, want []", decoded[0]["efforts"])
	}
}

func TestMergeDefaultIsOnlyTheReadersDefaultID(t *testing.T) {
	def := &clis.Definition{Roles: map[string]clis.RoleEntry{"worker": {Model: "def"}}}
	rows := Merge(Found{Default: "gone", Models: []Row{{ID: "a", Source: SourceTool}}}, def)
	if !reflect.DeepEqual(ids(rows), []string{"a", "gone", "def"}) {
		t.Fatalf("rows = %v, want the default id added as a tool row before the definition-only rows", ids(rows))
	}
	for _, row := range rows {
		if row.Default != (row.ID == "gone") {
			t.Errorf("row = %+v", row)
		}
	}
	if gone := findRow(rows, "gone"); gone.Source != SourceTool {
		t.Errorf("gone = %+v, want source tool", gone)
	}
}

func TestMergeEmitsNoToolDefaultRow(t *testing.T) {
	def := &clis.Definition{Roles: map[string]clis.RoleEntry{"worker": {Model: "m"}}}
	rows := Merge(Found{Default: "m"}, def)
	if findRow(rows, "tool-default") != nil || len(rows) != 1 {
		t.Errorf("rows = %+v, want just m", rows)
	}
}

func TestMergeClaudeAliasesGetEffortsFromTheShippedCanEffort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	def := shippedDef(t, "claude")
	found, err := discoverWith(*def.Discover, defaultEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	rows := Merge(found, def)
	if !reflect.DeepEqual(ids(rows), []string{"opus", "sonnet", "haiku", "fable"}) {
		t.Fatalf("rows = %v", ids(rows))
	}
	for _, row := range rows {
		if row.Source != SourceAlias || !reflect.DeepEqual(row.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
			t.Errorf("row = %+v, want an alias row with claude's can.effort", row)
		}
	}
}

func TestMergeCodexKeepsDiscoveredFirstThenTheShippedModelsSorted(t *testing.T) {
	def := shippedDef(t, "codex")
	found := Found{Default: "gpt-6.2-sol", Models: []Row{
		{ID: "gpt-6.2-sol", Label: "GPT-6.2-Sol", Efforts: []string{"low", "medium", "high", "xhigh"}, Source: SourceTool},
	}}
	rows := Merge(found, def)
	if want := []string{"gpt-6.2-sol", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-6.3-astra"}; !reflect.DeepEqual(ids(rows), want) {
		t.Fatalf("rows = %v, want %v", ids(rows), want)
	}
	if !rows[0].Default || rows[0].Source != SourceTool {
		t.Errorf("first row = %+v", rows[0])
	}
	for _, row := range rows[1:] {
		if row.Source != SourceDefinition || row.Default || !reflect.DeepEqual(row.Efforts, []string{"low", "medium", "high", "xhigh"}) {
			t.Errorf("row = %+v, want a definition row with codex's can.effort", row)
		}
	}
}
