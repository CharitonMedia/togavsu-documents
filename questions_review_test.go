package documents

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/CharitonMedia/togavsu/pkg/modulekit/forms"
)

// MOD-TPL-10: a money question inside a repeating group gets the same two-decimal
// check as one at the top level. 12.345 is refused, never rounded, and the problem
// names the indexed question path, for answers posted from the form and sent as JSON.
func TestMODTPL10GroupMoneyPrecision(t *testing.T) {
	qs, problems := checkQuestions([]Question{
		{Name: "fee", Type: qMoney, Label: "Fee"},
		{Name: "costs", Type: qGroup, Label: "Costs", Fields: []Question{
			{Name: "what", Type: qText, Label: "What"},
			{Name: "amount", Type: qMoney, Label: "Amount"},
		}},
	})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	owners := map[string]Template{"fee": {Name: "Bill"}, "costs": {Name: "Bill"}}
	posted := url.Values{
		"__present":      {"fee", "costs", "costs[0].what", "costs[0].amount", "costs[1].what", "costs[1].amount"},
		"fee":            {"100.25"},
		"costs[0].__row": {""}, "costs[0].what": {"Filing"}, "costs[0].amount": {"12.34"},
		"costs[1].__row": {""}, "costs[1].what": {"Service"}, "costs[1].amount": {"12.345"},
	}
	for name, ans := range map[string]forms.Answers{
		"form": formAnswers(qs, posted),
		"json": jsonAnswers(qs, map[string]any{"fee": "100.25", "costs": []any{
			map[string]any{"what": "Filing", "amount": "12.34"}, map[string]any{"what": "Service", "amount": 12.345}}}),
	} {
		got := checkAnswers(qs, ans, owners)
		want := []Missing{{TemplateName: "Bill", Token: "answers.costs[1].amount", Reason: "money has at most two decimal places"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: problems %+v, want %+v", name, got, want)
		}
		for _, m := range got {
			if strings.Contains(m.Reason, "12.345") || strings.Contains(m.Token, "12.345") {
				t.Errorf("%s: a problem holds the answer: %+v", name, m)
			}
		}
	}
	// Cents in every row pass, as does a group or row its condition hides.
	ok := jsonAnswers(qs, map[string]any{"costs": []any{map[string]any{"amount": "12.30"}, map[string]any{"amount": 7}}})
	if m := checkAnswers(qs, ok, owners); len(m) != 0 {
		t.Errorf("cents refused: %+v", m)
	}
	hidden, _ := checkQuestions([]Question{
		{Name: "billed", Type: qYesNo, Label: "Billed"},
		{Name: "costs", Type: qGroup, Label: "Costs", When: &forms.Condition{Op: forms.OpEq, Field: "billed", Value: true}, Fields: []Question{
			{Name: "kind", Type: qText, Label: "Kind"},
			{Name: "amount", Type: qMoney, Label: "Amount", When: &forms.Condition{Op: forms.OpEq, Field: "kind", Value: "cash"}},
		}},
	})
	cases := []struct {
		ans  map[string]any
		want int
	}{
		{map[string]any{"billed": false, "costs": []any{map[string]any{"kind": "cash", "amount": 1.005}}}, 0},
		{map[string]any{"billed": true, "costs": []any{map[string]any{"kind": "card", "amount": 1.005}}}, 0},
		{map[string]any{"billed": true, "costs": []any{map[string]any{"kind": "cash", "amount": 1.005}}}, 1},
	}
	for _, c := range cases {
		if m := checkAnswers(hidden, jsonAnswers(hidden, c.ans), owners); len(m) != c.want {
			t.Errorf("%v: problems %+v, want %d", c.ans, m, c.want)
		}
	}
}
