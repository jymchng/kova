// Package meta - annotation processors.
//
// An annotation processor is a compile-time function that inspects
// applications of a user-declared @annotation and emits generated
// declarations based on the annotation values. Unlike attribute
// macros, annotation processors do NOT replace the annotated
// declaration; instead they ADD new declarations alongside it.
//
// Processors are declared with @annotation_processor and have the
// signature:
//
//   @annotation_processor
//   fn process_Route(name: &str, target: &str, args: &str) -> TokenStream {
//       // name = annotation name (e.g. "Route")
//       // target = annotated item name (e.g. "get_users")
//       // args = raw source text of the annotation arguments
//       // Returns: source code of additional declarations to insert
//   }
//
// The processor name must follow the convention process_<AnnotationName>
// (e.g. process_Route handles @Route). The compiler dispatches each
// applied @annotation to the matching processor (if any).
//
// Processors run AFTER annotation schemas are collected and BEFORE
// semantic analysis. Generated code undergoes normal validation.
package meta

import (
        "fmt"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// AnnotationProcessor is a compile-time function that processes
// applications of a specific user-declared annotation.
type AnnotationProcessor struct {
        // Annotation is the annotation name this processor handles
        // (e.g. "Route"). Derived from the function name: process_Route
        // handles @Route.
        Annotation string
        // Decl is the AST function declaration.
        Decl *ast.FnDecl
        // Span is the source location of the @annotation_processor attribute.
        Span diagnostics.Span
        // Module is the source module path where the processor was defined.
        Module string
        // IsPub indicates whether the processor was declared with `pub`.
        IsPub bool
}

// ProcessorRegistry holds all annotation processors collected from the
// program, keyed by annotation name.
type ProcessorRegistry struct {
        processors map[string]*AnnotationProcessor
}

// NewProcessorRegistry constructs an empty registry.
func NewProcessorRegistry() *ProcessorRegistry {
        return &ProcessorRegistry{processors: make(map[string]*AnnotationProcessor)}
}

// Register adds an annotation processor.
func (r *ProcessorRegistry) Register(p *AnnotationProcessor) {
        r.processors[p.Annotation] = p
}

// Lookup returns the processor for the given annotation name or nil.
func (r *ProcessorRegistry) Lookup(annotationName string) *AnnotationProcessor {
        if r == nil {
                return nil
        }
        return r.processors[annotationName]
}

// CollectProcessors scans all files for @annotation_processor fn
// declarations and registers them. The processor's Annotation field
// is derived from the function name: process_Route handles @Route.
// If the function name doesn't follow this convention, an error is
// reported.
func CollectProcessors(files []*ast.File, modulePaths []string, r *ProcessorRegistry, bag *diagnostics.Bag) {
        for i, f := range files {
                modPath := ""
                if modulePaths != nil && i < len(modulePaths) {
                        modPath = modulePaths[i]
                }
                for _, item := range f.Items {
                        fn, ok := item.(*ast.FnDecl)
                        if !ok {
                                continue
                        }
                        var apSpan diagnostics.Span
                        found := false
                        for _, attr := range fn.Attrs {
                                if attr.Name == "annotation_processor" {
                                        apSpan = attr.Span
                                        found = true
                                        break
                                }
                        }
                        if !found {
                                continue
                        }
                        annotName := processorAnnotationName(fn.Name)
                        if annotName == "" {
                                bag.Error(diagnostics.EMeta006, apSpan,
                                        "annotation processor name '%s' does not follow convention 'process_<Name>'",
                                        fn.Name)
                                continue
                        }
                        r.Register(&AnnotationProcessor{
                                Annotation: annotName,
                                Decl:       fn,
                                Span:       apSpan,
                                Module:     modPath,
                                IsPub:      fn.Visibility == ast.VisPub,
                        })
                }
        }
}

// processorAnnotationName extracts the annotation name from a processor
// function name. Returns "" if the name doesn't follow the
// process_<AnnotationName> convention.
func processorAnnotationName(fnName string) string {
        if !strings.HasPrefix(fnName, "process_") {
                return ""
        }
        return fnName[len("process_"):]
}

// RunProcessors walks all files and, for each applied @annotation
// whose name matches a registered processor, invokes the processor
// and appends the generated items to the SAME file. Processors do
// NOT replace the annotated declaration — they add additional items
// alongside it.
//
// Processors are skipped for built-in annotations (derive, inline,
// deprecated, attribute, annotation, proc_macro, derive_macro,
// attr_macro, func_macro, cfg, annotation_processor).
//
// The caller's module path is checked against the processor's defining
// module to enforce visibility: a processor must be `pub` to handle
// annotations applied outside its defining module.
func RunProcessors(files []*ast.File, modulePaths []string, pr *ProcessorRegistry, pt *ProcMacroTable, bag *diagnostics.Bag) {
        if pr == nil {
                return
        }
        for i, f := range files {
                callerModule := ""
                if modulePaths != nil && i < len(modulePaths) {
                        callerModule = modulePaths[i]
                }
                var additions []ast.Item
                for _, item := range f.Items {
                        attrs := getItemAttrs(item)
                        for _, attr := range attrs {
                                if IsBuiltinAttr(attr.Name) {
                                        continue
                                }
                                p := pr.Lookup(attr.Name)
                                if p == nil {
                                        continue
                                }
                                // Visibility check
                                if !checkMacroVisible(p.Module, p.IsPub, callerModule) {
                                        bag.Error(diagnostics.EMeta005, attr.Span,
                                                "annotation processor for '@%s' is not exported from module '%s'",
                                                attr.Name, p.Module)
                                        continue
                                }
                                // Get the annotated item's name
                                targetName := getItemName(item)
                                // Render annotation args as source text
                                argsText := renderAnnotationArgs(attr)
                                // Invoke the processor
                                items, errMsg := invokeProcessor(p, pt, attr.Name, targetName, argsText, bag)
                                if errMsg != "" {
                                        bag.Error(diagnostics.EMeta001, attr.Span, "%s", errMsg)
                                        continue
                                }
                                additions = append(additions, items...)
                        }
                }
                f.Items = append(f.Items, additions...)
        }
}

// invokeProcessor runs a single annotation processor with the given
// annotation name, target item name, and args source text. Returns
// the generated items.
func invokeProcessor(p *AnnotationProcessor, pt *ProcMacroTable, annotName, targetName, argsText string, bag *diagnostics.Bag) ([]ast.Item, string) {
        interp := newProcInterp(bag)
        interp.table = pt
        env := make(map[string]Value)
        // Bind parameters by name. We look at the declared parameter
        // names and bind in order: name, target, args.
        if len(p.Decl.Params) >= 1 {
                env[p.Decl.Params[0].Name] = Value{Kind: ValueString, Str: annotName}
        }
        if len(p.Decl.Params) >= 2 {
                env[p.Decl.Params[1].Name] = Value{Kind: ValueString, Str: targetName}
        }
        if len(p.Decl.Params) >= 3 {
                env[p.Decl.Params[2].Name] = Value{Kind: ValueString, Str: argsText}
        }
        result, err := interp.execBlock(p.Decl.Body, env)
        if err != "" {
                return nil, fmt.Sprintf("annotation processor %s: %s", p.Annotation, err)
        }
        if result.Kind != ValueTokenStream {
                return nil, fmt.Sprintf("annotation processor %s: must return a TokenStream, got %s", p.Annotation, valueKindName(result.Kind))
        }
        renderedSrc := result.TS.Render()
        if strings.TrimSpace(renderedSrc) == "" {
                return nil, ""
        }
        items, perr := parseGeneratedSource(renderedSrc, p.Annotation, "processor", bag)
        if perr != "" {
                return nil, perr
        }
        return items, ""
}

// renderAnnotationArgs renders an attribute's arguments as a comma-
// separated string of "key: value" pairs. Used to pass annotation
// values to processors.
func renderAnnotationArgs(attr ast.Attribute) string {
        var parts []string
        for _, kv := range attr.Args {
                parts = append(parts, kv.Key+": "+renderAnnotArgExpr(kv.Value))
        }
        for _, p := range attr.PosArgs {
                parts = append(parts, renderAnnotArgExpr(p))
        }
        return strings.Join(parts, ", ")
}

func renderAnnotArgExpr(e ast.Expr) string {
        if e == nil {
                return ""
        }
        switch v := e.(type) {
        case *ast.IntLit:
                return v.Raw
        case *ast.StringLit:
                return `"` + v.Value + `"`
        case *ast.BoolLit:
                if v.Value {
                        return "true"
                }
                return "false"
        case *ast.Ident:
                if len(v.Path) > 0 {
                        return strings.Join(v.Path, "::")
                }
        }
        return ""
}