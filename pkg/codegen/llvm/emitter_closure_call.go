package llvm

import (
	"fmt"
	"strings"

	"github.com/kova/kova-compiler/pkg/sema"
)

// emitClosureCall emits a call to a closure value and returns the result register.
//
// closureVal is the lowered closure value:
//   - For a non-capturing closure (TypeFn): a function pointer (e.g. "@__kova_closure_3"
//     or an SSA register holding a function pointer).
//   - For a capturing closure (TypeClosure): a { i8* fn_ptr, i8* env_ptr } fat pointer.
//
// argVals are the already-lowered argument value registers. argTys are the
// corresponding HIR types (used for LLVM type emission). retTy is the expected
// return type.
//
// For capturing closures, the env_ptr is passed as the first argument to the
// generated closure function.
func (e *Emitter) emitClosureCall(closureVal string, closureTy *sema.Type, argVals []string, argTys []*sema.Type, retTy *sema.Type) string {
	if closureTy == nil {
		return "undef"
	}
	// Build the LLVM types for the arguments.
	argLLs := make([]string, len(argTys))
	for i, at := range argTys {
		argLLs[i] = e.llvmType(at)
	}
	retLL := e.llvmType(retTy)
	if retLL == "{}" {
		retLL = "void"
	}

	if closureTy.Kind == sema.TypeClosure {
		// Capturing closure: closureVal is { i8* fn_ptr, i8* env_ptr }.
		// (However, if closureVal is an SSA register we should extract from it.
		// If it's the result of insertvalue, it's already a { i8*, i8* } value.)
		fnPtr := e.fresh("cc.fn")
		e.emitf("%s = extractvalue { i8*, i8* } %s, 0", fnPtr, closureVal)
		envPtr := e.fresh("cc.env")
		e.emitf("%s = extractvalue { i8*, i8* } %s, 1", envPtr, closureVal)
		// Build args: env_ptr first, then user args.
		var args []string
		args = append(args, "i8* "+envPtr)
		for i, v := range argVals {
			args = append(args, argLLs[i]+" "+v)
		}
		// Build function pointer type: ret (i8*, argLLs...)*
		var paramLLs []string
		paramLLs = append(paramLLs, "i8*")
		paramLLs = append(paramLLs, argLLs...)
		fnPtrTy := retLL + " (" + strings.Join(paramLLs, ", ") + ")*"
		if retLL == "void" {
			fnPtrTy = "void (" + strings.Join(paramLLs, ", ") + ")*"
		}
		castFn := e.fresh("cc.cast")
		e.emitf("%s = bitcast i8* %s to %s", castFn, fnPtr, fnPtrTy)
		if retLL == "void" {
			e.emitf("call void %s(%s)", castFn, strings.Join(args, ", "))
			return ""
		}
		reg := e.fresh("cc.call")
		e.emitf("%s = call %s %s(%s)", reg, retLL, castFn, strings.Join(args, ", "))
		return reg
	}

	// Non-capturing closure: closureVal is a function pointer (e.g. "@name" or an SSA reg).
	var args []string
	for i, v := range argVals {
		args = append(args, argLLs[i]+" "+v)
	}
	// Build function pointer type.
	fnPtrTy := retLL + " (" + strings.Join(argLLs, ", ") + ")*"
	if retLL == "void" {
		fnPtrTy = "void (" + strings.Join(argLLs, ", ") + ")*"
	}
	// If closureVal starts with @ (direct function name), emit a direct call.
	if strings.HasPrefix(closureVal, "@") {
		if retLL == "void" {
			e.emitf("call void %s(%s)", closureVal, strings.Join(args, ", "))
			return ""
		}
		reg := e.fresh("cc.call")
		e.emitf("%s = call %s %s(%s)", reg, retLL, closureVal, strings.Join(args, ", "))
		return reg
	}
	// Otherwise, bitcast the SSA value to the right fn ptr type and call indirectly.
	castFn := e.fresh("cc.cast")
	e.emitf("%s = bitcast i8* %s to %s", castFn, closureVal, fnPtrTy)
	if retLL == "void" {
		e.emitf("call void %s(%s)", castFn, strings.Join(args, ", "))
		return ""
	}
	reg := e.fresh("cc.call")
	e.emitf("%s = call %s %s(%s)", reg, retLL, castFn, strings.Join(args, ", "))
	return reg
}

// Ensure fmt is used (avoids unused import if the file is the only one using fmt).
var _ = fmt.Sprintf
