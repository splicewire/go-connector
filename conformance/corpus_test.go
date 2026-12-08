package conformance

import (
	"strings"
	"testing"
)

// These tests hold what parseCorpus takes as a file of the corpus and what it refuses. They give
// it bytes written here, so they hold whatever cases/ has in it and whichever API the table was
// generated for.

// kept is an entry for a method that has no case, as the recorder writes one.
const kept = `{"method":"create","reason":"typeHasNoValue","detail":"no value can be written for the body"}`

// naming is a file of the domain fragments with no case and these entries for methods without
// one.
func naming(entries string) []byte {
	return []byte(`{"contract":1,"domain":"fragments","cases":[],"uncased":[` + entries + `]}`)
}

func TestAMethodWithNoCaseIsNamedWithItsReason(t *testing.T) {
	recorded, err := parseCorpus(naming(kept), "fragments")
	if err != nil {
		t.Fatalf("the file was refused: it %v", err)
	}

	if len(recorded.Uncased) != 1 {
		t.Fatalf("the file names %d methods without a case, want 1", len(recorded.Uncased))
	}
	entry := recorded.Uncased[0]
	if entry.Method != "create" || entry.Reason != "typeHasNoValue" || entry.Detail != "no value can be written for the body" {
		t.Errorf("the entry was read as %+v", entry)
	}
}

func TestEveryReasonAMethodHasNoCaseForIsTaken(t *testing.T) {
	for _, reason := range []string{"pathArgumentType", "pathValueReserved", "typeHasNoValue", "requiredCycle", "emptyRecord"} {
		entry := `{"detail":"why","method":"update","reason":"` + reason + `"}`

		recorded, err := parseCorpus(naming(kept+","+entry), "fragments")
		if err != nil {
			t.Fatalf("a file giving the reason %s was refused: it %v", reason, err)
		}

		if len(recorded.Uncased) != 2 || string(recorded.Uncased[1].Reason) != reason || recorded.Uncased[1].Method != "update" {
			t.Errorf("the entries were read as %+v", recorded.Uncased)
		}
	}
}

// A file with no case passes when it names a method without one. So what it names has to be an
// entry: the method, the reason and the detail, and a reason from the list.
func TestAnUncasedEntryThatIsNotOneIsRefused(t *testing.T) {
	for _, one := range []struct {
		name  string
		entry string
		why   string
	}{
		{"null", `null`, "null where an object has to be"},
		{"a string", `"create"`, ""},
		{"a list", `["create","typeHasNoValue","why"]`, ""},
		{"an empty object", `{}`, "missing field `method`"},
		{"no method", `{"reason":"typeHasNoValue","detail":"why"}`, "missing field `method`"},
		{"no reason", `{"method":"create","detail":"why"}`, "missing field `reason`"},
		{"no detail", `{"method":"create","reason":"typeHasNoValue"}`, "missing field `detail`"},
		{"a null method", `{"method":null,"reason":"typeHasNoValue","detail":"why"}`, "the field `method` is null"},
		{"a null reason", `{"method":"create","reason":null,"detail":"why"}`, "the field `reason` is null"},
		{"a null detail", `{"method":"create","reason":"typeHasNoValue","detail":null}`, "the field `detail` is null"},
		{"a method that is not a string", `{"method":7,"reason":"typeHasNoValue","detail":"why"}`, ""},
		{"a reason that is not a string", `{"method":"create","reason":3,"detail":"why"}`, ""},
		{"a detail that is not a string", `{"method":"create","reason":"typeHasNoValue","detail":["why"]}`, ""},
		{"another field", `{"method":"create","reason":"typeHasNoValue","detail":"why","note":"x"}`, "unknown field `note`"},
		{"a reason outside the list", `{"method":"create","reason":"tooHard","detail":"why"}`, "unknown reason `tooHard`"},
		{"a reason spelled another way", `{"method":"create","reason":"TypeHasNoValue","detail":"why"}`, "unknown reason `TypeHasNoValue`"},
		{"an empty reason", `{"method":"create","reason":"","detail":"why"}`, "unknown reason ``"},
		{"an empty method", `{"method":"","reason":"typeHasNoValue","detail":"why"}`, "the field `method` names no method"},
		{"a blank method", `{"method":" \t","reason":"typeHasNoValue","detail":"why"}`, "the field `method` names no method"},
		{"an empty detail", `{"method":"create","reason":"typeHasNoValue","detail":""}`, "the field `detail` says nothing"},
		{"a blank detail", `{"method":"create","reason":"typeHasNoValue","detail":"  "}`, "the field `detail` says nothing"},
	} {
		t.Run(one.name, func(t *testing.T) {
			// Alone, and after an entry that is one.
			for _, entries := range []string{one.entry, kept + "," + one.entry} {
				_, err := parseCorpus(naming(entries), "fragments")
				if err == nil {
					t.Fatalf("a file whose uncased entries are %s was taken", entries)
				}
				if !strings.HasPrefix(err.Error(), "is not a file of the corpus: ") || !strings.Contains(err.Error(), one.why) {
					t.Errorf("the file was refused because it %v, want it refused as no file of the corpus for %q", err, one.why)
				}
			}
		})
	}
}

func TestAFileThatIsNotOneOfTheCorpusIsRefused(t *testing.T) {
	for _, one := range []struct {
		name string
		text string
		why  string
	}{
		{"cut short", `{"contract":1,"domain":"fragments",`, "is not a file of the corpus: "},
		{"more after it", string(naming(kept)) + `{}`, "is not a file of the corpus: there is more after the value"},
		{"null", `null`, "is not a file of the corpus: null where an object has to be"},
		{"no uncased member", `{"contract":1,"domain":"fragments","cases":[]}`, "is not a file of the corpus: missing field `uncased`"},
		{"uncased is null", `{"contract":1,"domain":"fragments","cases":[],"uncased":null}`, "is not a file of the corpus: the field `uncased` is null"},
		{"uncased is not a list", `{"contract":1,"domain":"fragments","cases":[],"uncased":{}}`, "is not a file of the corpus: "},
		{"another field", `{"contract":1,"domain":"fragments","cases":[],"uncased":[` + kept + `],"note":"x"}`, "is not a file of the corpus: unknown field `note`"},
		{"another version of the contract", `{"contract":2,"domain":"fragments","cases":[],"uncased":[` + kept + `]}`, "is written for another version of the contract"},
		{"another domain", `{"contract":1,"domain":"tags","cases":[],"uncased":[` + kept + `]}`, "holds the cases of another domain"},
		{"nothing in it", string(naming("")), "has no case and names no method without one, so it proves nothing"},
	} {
		t.Run(one.name, func(t *testing.T) {
			_, err := parseCorpus([]byte(one.text), "fragments")
			if err == nil {
				t.Fatalf("the file was taken: %s", one.text)
			}
			if !strings.HasPrefix(err.Error(), one.why) {
				t.Errorf("the file was refused because it %v, want %q", err, one.why)
			}
		})
	}
}
