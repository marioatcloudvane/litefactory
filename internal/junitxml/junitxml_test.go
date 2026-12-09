package junitxml

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseReadsEveryCaseOfNestedSuites(t *testing.T) {
	doc := `<?xml version="1.0" encoding="utf-8"?>
<testsuites>
 <testsuite name="pytest" tests="5">
  <testcase classname="tests.test_api" name="test_tp_010_create" time="0.1"/>
  <testcase classname="tests.test_api" name="test_tp_011_delete"><failure message="assert 1 == 2&#10;more">trace</failure></testcase>
  <testcase classname="tests.test_api" name="test_boom"><error message="fixture missing"/></testcase>
  <testcase classname="tests.test_api" name="test_later"><skipped message="not yet"/></testcase>
  <testsuite name="inner"><testcase name="TestBare"/></testsuite>
 </testsuite>
</testsuites>`
	got, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []Case{
		{ID: "TestBare", Status: Passed},
		{ID: "tests.test_api::test_boom", Status: Error, Message: "fixture missing"},
		{ID: "tests.test_api::test_later", Status: Skipped, Message: "not yet"},
		{ID: "tests.test_api::test_tp_010_create", Status: Passed},
		{ID: "tests.test_api::test_tp_011_delete", Status: Failed, Message: "assert 1 == 2 more"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %+v\nwant %+v", got, want)
	}
}

func TestParseKeepsTheWorstStateOfARepeatedCase(t *testing.T) {
	doc := `<testsuite><testcase classname="a" name="t"/><testcase classname="a" name="t"><failure/></testcase><testcase classname="a" name="t"/></testsuite>`
	got, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != Failed {
		t.Fatalf("Parse = %+v", got)
	}
}

func TestParseAcceptsAnEmptySuite(t *testing.T) {
	got, err := Parse(strings.NewReader(`<testsuites/>`))
	if err != nil || len(got) != 0 {
		t.Fatalf("Parse = %+v, %v", got, err)
	}
}

func TestParseRefusesWhatIsNotJUnit(t *testing.T) {
	for name, doc := range map[string]string{
		"other root": `<html><testcase name="x"/></html>`,
		"empty":      ``,
	} {
		if _, err := Parse(strings.NewReader(doc)); !errors.Is(err, ErrNotJUnit) {
			t.Errorf("%s: err = %v, want ErrNotJUnit", name, err)
		}
	}
	for name, doc := range map[string]string{
		"truncated": `<testsuite><testcase name="x">`,
		"nameless":  `<testsuite><testcase/></testsuite>`,
	} {
		if _, err := Parse(strings.NewReader(doc)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestMessageIsClipped(t *testing.T) {
	doc := `<testsuite><testcase name="t"><failure message="` + strings.Repeat("é", 400) + `"/></testcase></testsuite>`
	got, err := Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(got[0].Message) > MaxMessage+len("…") || !strings.HasSuffix(got[0].Message, "…") {
		t.Fatalf("message of %d bytes", len(got[0].Message))
	}
}
