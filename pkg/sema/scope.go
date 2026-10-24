package sema

import (
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Scope is a lexical scope with a parent chain.
type Scope struct {
	Parent  *Scope
	Symbols map[string]*Symbol
	// Function this scope belongs to (or nil for global).
	Func    *Function
	// The local-variable index counter for codegen.
	NextSlot int
}

// NewScope creates a child scope.
func NewScope(parent *Scope) *Scope {
	return &Scope{Parent: parent, Symbols: make(map[string]*Symbol)}
}

// Define inserts a symbol; returns false if name already declared in this scope.
func (s *Scope) Define(name string, sym *Symbol) bool {
	if _, ok := s.Symbols[name]; ok {
		return false
	}
	s.Symbols[name] = sym
	return true
}

// Lookup walks up the scope chain to find a symbol.
func (s *Scope) Lookup(name string) *Symbol {
	for cur := s; cur != nil; cur = cur.Parent {
		if sym, ok := cur.Symbols[name]; ok {
			return sym
		}
	}
	return nil
}

// LookupLocal searches only local scopes (not the module/global scope).
func (s *Scope) LookupLocal(name string) *Symbol {
	for cur := s; cur != nil && cur.Parent != nil; cur = cur.Parent {
		if sym, ok := cur.Symbols[name]; ok {
			return sym
		}
	}
	return nil
}

// NewSlot allocates a local variable slot index.
func (s *Scope) NewSlot() int {
	// Walk up to function scope; allocate there.
	root := s
	for root.Parent != nil && root.Parent.Parent != nil {
		root = root.Parent
	}
	root.NextSlot++
	return root.NextSlot - 1
}

// errorf is a convenience helper that reports an error at the given span
// using the diagnostics bag of the current program.
func errorf(prog *Program, code diagnostics.Code, span diagnostics.Span, format string, args ...any) {
	if prog != nil && prog.Bag != nil {
		prog.Bag.Error(code, span, format, args...)
	}
}
