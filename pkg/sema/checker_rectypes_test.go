package sema

import (
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestInlineRecursiveEnumRejected covers the rejection of a struct/enum that
// stores itself by value: the layout cannot be finite, so the checker must
// report a source-level diagnostic (naming the cycle and telling the user to
// indirect) instead of emitting a half-resolved size that produces invalid
// LLVM IR (the program used to type-check and then failed in llc) or, for a
// recursive generic enum, recursing forever.
func TestInlineRecursiveEnumRejected(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string // substring of the diagnostic
		needle string // the source line the diagnostic must point at
	}{
		{
			name: "enum containing itself",
			src: `enum Expr {
    Lit(i32),
    Neg(Expr),
}

fn main() {
    let e = Expr::Lit(1);
    println(1);
}
`,
			want:   "recursive enum `Expr` has infinite size (cycle: Expr -> Expr::Neg -> Expr)",
			needle: "Neg(Expr)",
		},
		{
			name: "mutually recursive enums",
			src: `enum A {
    One(B),
}

enum B {
    Two(A),
}

fn main() {
    println(1);
}
`,
			want: "has infinite size (cycle: A -> A::One -> B",
		},
		{
			name: "enum through a struct",
			src: `struct Holder {
    e: E,
}

enum E {
    Wrap(Holder),
}

fn main() {
    println(1);
}
`,
			want: "has infinite size",
		},
		{
			name: "generic enum containing itself",
			src: `enum List[T] {
    Nil,
    Cons(T, List[T]),
}

fn main() {
    println(1);
}
`,
			want:   "recursive enum `List` has infinite size (cycle: List -> List::Cons -> List)",
			needle: "Cons(T, List[T])",
		},
		{
			name: "generic parameter instantiated with the enclosing enum",
			src: `enum Wrap[T] {
    One(T),
}

enum F {
    Mk(Wrap[F]),
}

fn main() {
    println(1);
}
`,
			want: "has infinite size",
		},
		{
			// A `type A = B` alias is transparent: the payload really is an
			// inline Expr even though the source never spells `Expr` there.
			name: "enum payload spelled through an alias",
			src: `type ExprAlias = Expr

enum Expr {
    Lit(i32),
    Neg(ExprAlias),
}

fn main() {
    println(1);
}
`,
			want:   "recursive enum `Expr` has infinite size (cycle: Expr -> Expr::Neg -> Expr)",
			needle: "Neg(ExprAlias)",
		},
		{
			name: "struct field spelled through an alias",
			src: `type NodeAlias = Node

struct Node {
    value: i32,
    next: NodeAlias,
}

fn main() {
    println(1);
}
`,
			want:   "recursive struct `Node` has infinite size (cycle: Node -> Node.next -> Node)",
			needle: "next: NodeAlias",
		},
		{
			name: "alias chain to the enclosing enum",
			src: `type A = B
type B = Expr

enum Expr {
    Lit(i32),
    Neg(A),
}

fn main() {
    println(1);
}
`,
			want:   "has infinite size (cycle: Expr -> Expr::Neg -> Expr)",
			needle: "Neg(A)",
		},
		{
			name: "generic alias instantiated with the enclosing enum",
			src: `type Pair[T] = (T, T)

enum E {
    Lit(i32),
    Twice(Pair[E]),
}

fn main() {
    println(1);
}
`,
			want:   "recursive enum `E` has infinite size (cycle: E -> E::Twice -> E)",
			needle: "Twice(Pair[E])",
		},
		{
			// The builtin Option layout is inline, so an alias inside it does
			// not break the cycle.
			name: "alias inside the inline Option layout",
			src: `type EA = E

enum E {
    Lit(i32),
    A(Option[EA]),
}

fn main() {
    println(1);
}
`,
			want:   "has infinite size (cycle: E -> E::A -> E)",
			needle: "A(Option[EA])",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bag := checkCtorSrc(t, tc.src)
			d, ok := findDiagnostic(bag, diagnostics.SeverityError, tc.want)
			if !ok {
				t.Fatalf("expected an error containing %q, got %v", tc.want, allMessages(bag))
			}
			if tc.needle != "" {
				assertLocatedOnLine(t, tc.src, d, tc.needle)
			}
			if !strings.Contains(d.Message, "indirect it") {
				t.Fatalf("diagnostic %q does not tell the user how to fix it", d.Message)
			}
		})
	}
}

// TestInlineRecursiveIndirectionAccepted is the guard against over-rejecting:
// a type that contains itself through an indirection (a reference, or a
// heap-backed container such as Vec) has a finite layout and must keep
// type-checking.
func TestInlineRecursiveIndirectionAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "payload behind Vec",
			src: `enum Expr {
    Lit(i32),
    List(Vec[Expr]),
}

fn main() {
    let e = Expr::Lit(1);
    println(1);
}
`,
		},
		{
			name: "payload behind a reference",
			src: `struct Node {
    value: i32,
    next: &Node,
}

fn main() {
    println(1);
}
`,
		},
		{
			name: "enum payload behind a reference",
			src: `enum Expr {
    Lit(i32),
    Ref(&Expr),
}

fn main() {
    let e = Expr::Lit(1);
    println(1);
}
`,
		},
		{
			name: "generic enum recursing through Vec",
			src: `enum Tree[T] {
    Leaf(T),
    Kids(Vec[Tree[T]]),
}

fn main() {
    println(1);
}
`,
		},
		{
			name: "ordinary enum with several payload shapes",
			src: `enum Message {
    Quit,
    Number(i32),
    Pair(i32, String),
}

fn main() {
    let m = Message::Number(1);
    println(1);
}
`,
		},
		{
			// The alias is transparent, but its target is heap-backed, so the
			// layout stays finite and the program must keep type-checking.
			name: "alias to a heap container",
			src: `type ExprList = Vec[Expr]

enum Expr {
    Lit(i32),
    Many(ExprList),
}

fn main() {
    let e = Expr::Lit(1);
    println(1);
}
`,
		},
		{
			name: "generic alias to a heap container",
			src: `type GS[T] = Vec[T]

enum Tree {
    Leaf(i32),
    Kids(GS[Tree]),
}

fn main() {
    println(1);
}
`,
		},
		{
			name: "alias to a primitive",
			src: `type Age = i32

struct Person {
    age: Age,
    tags: Vec[Age],
}

fn main() {
    println(1);
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bag := checkCtorSrc(t, tc.src)
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, "infinite size") {
					t.Fatalf("layout of a finite type was rejected: %s", d.Message)
				}
			}
			if bag.HasErrors() {
				t.Fatalf("expected the program to type-check, got %v", allMessages(bag))
			}
		})
	}
}

// TestInlineRecursiveAliasCycleTerminates guards the alias-following walk
// against running away: a chain of aliases that only ever refers to other
// aliases never reaches a struct/enum, so it must be stopped by the depth cap
// rather than recursing forever. It must also not fabricate an infinite-size
// diagnostic for a declaration that does not store itself by value.
func TestInlineRecursiveAliasCycleTerminates(t *testing.T) {
	src := `type A = B
type B = A

enum E {
    Lit(i32),
    X(A),
}

fn main() {
    println(1);
}
`
	done := make(chan *diagnostics.Bag, 1)
	go func() { done <- checkCtorSrc(t, src) }()
	select {
	case bag := <-done:
		for _, d := range bag.Errors() {
			if strings.Contains(d.Message, "infinite size") {
				t.Fatalf("a declaration that does not store itself by value was rejected: %s", d.Message)
			}
		}
	case <-time.After(30 * time.Second):
		t.Fatal("an alias cycle made the inline-recursion walk hang")
	}
}

// allMessages renders every diagnostic for a failure message.
func allMessages(bag *diagnostics.Bag) string {
	var parts []string
	for _, d := range bag.All() {
		parts = append(parts, d.Message)
	}
	if len(parts) == 0 {
		return "(no diagnostics)"
	}
	return strings.Join(parts, " | ")
}
