package meta

import (
        "testing"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

func TestNewProcessorRegistry(t *testing.T) {
        r := NewProcessorRegistry()
        if r == nil {
                t.Fatal("NewProcessorRegistry returned nil")
        }
}

func TestProcessorRegistryRegisterAndLookup(t *testing.T) {
        r := NewProcessorRegistry()
        p := &AnnotationProcessor{
                Annotation: "Test",
                Decl:       &ast.FnDecl{Name: "process_Test"},
        }
        r.Register(p)
        if r.Lookup("Test") != p {
                t.Error("Lookup should return the registered processor")
        }
        // Unknown annotation
        if r.Lookup("Nonexistent") != nil {
                t.Error("Lookup for unknown annotation should return nil")
        }
}

func TestProcessorRegistryLookupOnNil(t *testing.T) {
        var r *ProcessorRegistry
        if r.Lookup("anything") != nil {
                t.Error("nil registry Lookup should return nil")
        }
}

func TestCollectProcessorsEmpty(t *testing.T) {
        r := NewProcessorRegistry()
        bag := diagnostics.NewBag()
        CollectProcessors(nil, nil, r, bag)
        // Should not crash and should not produce errors
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
}

func TestCollectProcessorsNoProcessors(t *testing.T) {
        // Files with no @annotation_processor declarations
        f := &ast.File{Items: []ast.Item{
                &ast.FnDecl{Name: "main"},
        }}
        r := NewProcessorRegistry()
        bag := diagnostics.NewBag()
        CollectProcessors([]*ast.File{f}, nil, r, bag)
        if bag.HasErrors() {
                t.Errorf("expected no errors, got: %v", bag.Errors())
        }
}
