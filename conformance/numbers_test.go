package conformance

import (
	"encoding/json"
	"testing"
)

// The replay compares a number by what it is worth, exactly. These pairs are the rule: the first
// table is one number spelled more than one way, the second is two numbers a float64 cannot tell
// apart. This file is written by hand, like replay_test.go, and reads nothing of the corpus.

func TestOneNumberSpelledAnotherWayIsTheSameNumber(t *testing.T) {
	for _, pair := range [][2]string{
		{"2", "2"},
		{"2", "2.0"},
		{"2", "2e0"},
		{"2.0", "2e0"},
		{"2", "0.2e1"},
		{"2", "20e-1"},
		{"2", "2E0"},
		{"2", "2e+0"},
		{"2", "2e-0"},
		{"1e2", "100"},
		{"1E2", "100.000"},
		{"-0", "0"},
		{"0", "0.0"},
		{"0", "0e5"},
		{"-0.0", "0e-7"},
		{"0.10", "0.1"},
		{"0.1", "1e-1"},
		{"-85", "-85.0"},
		{"-8.5", "-85e-1"},
		{"9007199254740993", "9007199254740993.0"},
		{"9007199254740993", "9.007199254740993e15"},
		{"-9007199254740993", "-9007199254740993.000"},
		{"9223372036854775807", "9223372036854775807"},
		{"9223372036854775807", "9223372036854775807.0"},
		{"9223372036854775808", "9223372036854775808.0"},
		{"18446744073709551615", "18446744073709551615.0"},
		{"18446744073709551615", "1.8446744073709551615e19"},
		{"85.0000000000000001", "850000000000000001e-16"},
		// An exponent no machine number holds is read as written and is never raised to.
		{"1e1000000000000000000000000", "10e999999999999999999999999"},
		{"1e-1000000000000000000000000", "0.1e-999999999999999999999999"},
	} {
		if !sameNumber(json.Number(pair[0]), json.Number(pair[1])) || !sameNumber(json.Number(pair[1]), json.Number(pair[0])) {
			t.Errorf("%s and %s are one number and were told apart", pair[0], pair[1])
		}
	}
}

func TestTwoNumbersAreNeverRoundedIntoOne(t *testing.T) {
	for _, pair := range [][2]string{
		{"2", "3"},
		{"2", "-2"},
		{"2", "20"},
		{"2", "0.2"},
		{"1e2", "1e3"},
		{"0", "1e-400"},
		// 2^53 and the whole number after it, which a float64 reads as 2^53.
		{"9007199254740993", "9007199254740992"},
		{"9007199254740993", "9007199254740992.0"},
		{"9007199254740993.0", "9007199254740992"},
		{"9007199254740993", "9.007199254740992e15"},
		{"-9007199254740993", "-9007199254740992"},
		{"-9007199254740993", "-9007199254740992.0"},
		{"-9007199254740993.0", "-9007199254740992"},
		{"85", "85.0000000000000001"},
		{"-85", "-85.0000000000000001"},
		{"0.1", "0.1000000000000000055511151231257827"},
		// The largest int64, the one below it and the one above it.
		{"9223372036854775807", "9223372036854775806"},
		{"9223372036854775807", "9223372036854775808.0"},
		{"9223372036854775807", "9223372036854775808"},
		{"9223372036854775807.0", "9.223372036854775808e18"},
		{"-9223372036854775808", "-9223372036854775809.0"},
		// The largest uint64 and the float64 nearest to it, which is 2^64.
		{"18446744073709551615", "1.8446744073709552e19"},
		{"18446744073709551615", "18446744073709551616"},
		{"18446744073709551615.0", "18446744073709551616.0"},
		{"1e1000000000000000000000000", "1e1000000000000000000000001"},
		{"1e400", "1e401"},
		{"1e-400", "1e-401"},
	} {
		if sameNumber(json.Number(pair[0]), json.Number(pair[1])) || sameNumber(json.Number(pair[1]), json.Number(pair[0])) {
			t.Errorf("%s and %s are two numbers and were read as one", pair[0], pair[1])
		}
	}
}

func TestATextThatIsNotANumberIsTheSameAsNothing(t *testing.T) {
	for _, text := range []string{"", "-", "+2", "02", "2.", ".2", "2e", "2e+", "0x2", "2 ", " 2", "2,0", "two", "NaN", "Infinity", "1_000", `"2"`, "true", "null", "[2]"} {
		if sameNumber(json.Number(text), json.Number(text)) {
			t.Errorf("%q is not a JSON number and was read as one", text)
		}
		if sameNumber(json.Number(text), json.Number("2")) || sameNumber(json.Number("2"), json.Number(text)) {
			t.Errorf("%q is not a JSON number and was read as 2", text)
		}
	}
}

func TestABodyIsComparedWithItsNumbersExact(t *testing.T) {
	read := func(text string) any {
		t.Helper()
		var value any
		if err := strict([]byte(text), &value); err != nil {
			t.Fatalf("%s was not read: %v", text, err)
		}
		return value
	}

	for _, pair := range [][2]string{
		{`{"tempo":85,"bars":[2,2.0,2e0]}`, `{"bars":[2.0,2e0,2],"tempo":85.0}`},
		{`{"id":9007199254740993}`, `{"id":9007199254740993.0}`},
		{`[{"at":{"offset":-0}}]`, `[{"at":{"offset":0}}]`},
	} {
		if !same(read(pair[0]), read(pair[1])) {
			t.Errorf("%s and %s are one body and were told apart", pair[0], pair[1])
		}
	}

	for _, pair := range [][2]string{
		{`{"id":9007199254740993}`, `{"id":9007199254740992.0}`},
		{`{"tempo":85}`, `{"tempo":85.0000000000000001}`},
		{`[{"at":{"offset":18446744073709551615}}]`, `[{"at":{"offset":1.8446744073709552e19}}]`},
		{`{"tempo":85}`, `{"tempo":"85"}`},
	} {
		if same(read(pair[0]), read(pair[1])) || same(read(pair[1]), read(pair[0])) {
			t.Errorf("%s and %s are two bodies and were read as one", pair[0], pair[1])
		}
	}
}
