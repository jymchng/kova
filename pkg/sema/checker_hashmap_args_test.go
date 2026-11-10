package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the argument typing of the HashMap/Set built-in methods.
//
// The key and value types of a map are fixed by the receiver, and the emitter
// stores the argument into a bucket slot of exactly that type. Before these
// checks the arguments were merely lowered and passed through, which had two
// consequences:
//
//   - `m.insert("apple", 1)` on a `HashMap[String, i32]` kept the `&str` view
//     for the key (a `{ ptr, i64 }` value) while the slot is a `String`
//     (`{ ptr, i64, i64 }`), and llc rejected the module: a String-keyed map
//     could not be compiled at all;
//   - a key of an unrelated type was accepted and produced either invalid IR or
//     a silently wrong lookup.
//
// checkMethodArgs now applies the coercions a declared parameter would get and
// reports E-CALL-112 when the argument genuinely does not convert.

// TestHashMapStringKeyAcceptsStrLiteral pins the coercion: a `&str` literal is a
// valid key for a `HashMap[String, V]` and is converted to the owned String the
// slot holds.
func TestHashMapStringKeyAcceptsStrLiteral(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let m = HashMap::new[String, i32]()
    m.insert("apple", 1)
    m.insert("apricot", 2)
    let n = m.get("apple")
    let c = m.contains("apricot")
    let r = m.remove("apple")
    let set = Set::new[String]()
    set.insert("a")
    let sc = set.contains("a")
    let sr = set.remove("a")
    println(f"{n} {c} {r} {sc} {sr}")
}
`)
	requireNoErrors(t, bag)
}

// TestHashMapWrongKeyTypeIsReported pins the diagnostic: an `i32` key on a
// String-keyed map names the method, the argument position and both types.
func TestHashMapWrongKeyTypeIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let m = HashMap::new[String, i32]()
    m.insert(1, 2)
}
`)
	all := bag.All()
	if len(all) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(all), all)
	}
	d := all[0]
	if d.Code != diagnostics.ECall112 {
		t.Fatalf("expected %s, got %s: %s", diagnostics.ECall112, d.Code, d.Message)
	}
	for _, want := range []string{"HashMap.insert", "argument 1", "i32", "String"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("message %q does not mention %q", d.Message, want)
		}
	}
}

// TestHashMapWrongValueTypeIsReported is the value half of the same rule: a
// `&str` value at an `i32` slot does not convert.
func TestHashMapWrongValueTypeIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let m = HashMap::new[i32, i32]()
    m.insert(1, "two")
}
`)
	requireDiagnostic(t, bag, diagnostics.ECall112, "HashMap.insert")
}

// TestSetWrongMemberTypeIsReported pins the set spelling of the rule.
func TestSetWrongMemberTypeIsReported(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let set = Set::new[i32]()
    set.insert("a")
    let c = set.contains("a")
    let r = set.remove("a")
    println(f"{c} {r}")
}
`)
	all := bag.All()
	if len(all) != 3 {
		t.Fatalf("expected one diagnostic per call, got %d: %v", len(all), all)
	}
	for _, d := range all {
		if d.Code != diagnostics.ECall112 {
			t.Errorf("expected %s, got %s: %s", diagnostics.ECall112, d.Code, d.Message)
		}
	}
}

func requireDiagnostic(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code, mention string) {
	t.Helper()
	for _, d := range bag.All() {
		if d.Code == code && strings.Contains(d.Message, mention) {
			return
		}
	}
	t.Fatalf("expected a %s diagnostic mentioning %q, got: %v", code, mention, bag.All())
}
