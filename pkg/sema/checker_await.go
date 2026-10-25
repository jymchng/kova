package sema

// blockHasRealAwait returns true if the block contains an AwaitExpr whose
// inner expression has type Future<T> (i.e. a real future that needs to be
// polled, not a sync-downgraded async fn returning T directly).
func blockHasRealAwait(b *Block) bool {
	if b == nil {
		return false
	}
	for _, s := range b.Stmts {
		if stmtHasRealAwait(s) {
			return true
		}
	}
	if b.Expr != nil && exprHasRealAwait(b.Expr) {
		return true
	}
	return false
}

// blockExprHasRealAwait is like blockHasRealAwait but takes a checked
// expression (the closure body, which may be either a Block-expr or a
// non-block expression). It first unwraps any BlockExpr to inspect the
// underlying Block; otherwise it directly checks the expression.
func blockExprHasRealAwait(ex Expr) bool {
	if ex == nil {
		return false
	}
	if be, ok := ex.(*BlockExpr); ok && be.Block != nil {
		return blockHasRealAwait(be.Block)
	}
	return exprHasRealAwait(ex)
}

func stmtHasRealAwait(s Stmt) bool {
	switch v := s.(type) {
	case *LetStmt:
		return v.Init != nil && exprHasRealAwait(v.Init)
	case *ExprStmt:
		return exprHasRealAwait(v.X)
	case *ReturnStmt:
		return v.Value != nil && exprHasRealAwait(v.Value)
	case *BreakStmt:
		return v.Value != nil && exprHasRealAwait(v.Value)
	case *AssignStmt:
		return exprHasRealAwait(v.Target) || exprHasRealAwait(v.Value)
	case *IfStmt:
		return exprHasRealAwait(v.Cond) || blockHasRealAwait(v.Then) || blockHasRealAwait(v.Else)
	case *WhileStmt:
		return exprHasRealAwait(v.Cond) || blockHasRealAwait(v.Body)
	case *LoopStmt:
		return blockHasRealAwait(v.Body)
	case *ForStmt:
		if v.Range != nil {
			return exprHasRealAwait(v.Range.Lo) || exprHasRealAwait(v.Range.Hi) || blockHasRealAwait(v.Body)
		}
		return exprHasRealAwait(v.Iter) || blockHasRealAwait(v.Body)
	case *MatchStmt:
		if exprHasRealAwait(v.Scrutinee) {
			return true
		}
		for _, a := range v.Arms {
			if blockHasRealAwait(a.Body) {
				return true
			}
		}
	}
	return false
}

func exprHasRealAwait(ex Expr) bool {
	if ex == nil {
		return false
	}
	switch v := ex.(type) {
	case *AwaitExpr:
		// Only count as "real" if the inner expression is a Future<T>.
		innerTy := v.Inner.Type()
		return innerTy != nil && innerTy.IsFuture()
	case *BinaryExpr:
		return exprHasRealAwait(v.L) || exprHasRealAwait(v.R)
	case *UnaryExpr:
		return exprHasRealAwait(v.X)
	case *CallExpr:
		for _, a := range v.Args {
			if exprHasRealAwait(a) {
				return true
			}
		}
	case *MethodCallExpr:
		if exprHasRealAwait(v.Recv) {
			return true
		}
		for _, a := range v.Args {
			if exprHasRealAwait(a) {
				return true
			}
		}
	case *FieldExpr:
		return exprHasRealAwait(v.Recv)
	case *IndexExpr:
		return exprHasRealAwait(v.Recv) || exprHasRealAwait(v.Idx)
	case *SliceExpr:
		return exprHasRealAwait(v.Recv) || exprHasRealAwait(v.Lo) || exprHasRealAwait(v.Hi) || exprHasRealAwait(v.Step)
	case *RefExpr:
		return exprHasRealAwait(v.Inner)
	case *DerefExpr:
		return exprHasRealAwait(v.Inner)
	case *ArrayLit:
		for _, el := range v.Elems {
			if exprHasRealAwait(el) {
				return true
			}
		}
	case *TupleLit:
		for _, el := range v.Elems {
			if exprHasRealAwait(el) {
				return true
			}
		}
	case *StructLit:
		for _, f := range v.Fields {
			if exprHasRealAwait(f.Value) {
				return true
			}
		}
	case *CastExpr:
		return exprHasRealAwait(v.X)
	case *CoerceExpr:
		// A trailing expression coerced to the function's return type (e.g.
		// `async fn f() -> String { await g() }` where g yields &str) is
		// wrapped in a CoerceExpr; the await inside still counts.
		return exprHasRealAwait(v.Inner)
	case *IfExpr:
		return exprHasRealAwait(v.Cond) || blockHasRealAwait(v.Then) || blockHasRealAwait(v.Else)
	case *BlockExpr:
		return blockHasRealAwait(v.Block)
	case *MatchExpr:
		if exprHasRealAwait(v.Scrutinee) {
			return true
		}
		for _, a := range v.Arms {
			if blockHasRealAwait(a.Body) {
				return true
			}
		}
	case *InterpExpr:
		for _, p := range v.Parts {
			if p.IsExpr && exprHasRealAwait(p.Expr) {
				return true
			}
		}
	case *BuiltinExpr:
		for _, a := range v.Args {
			if exprHasRealAwait(a) {
				return true
			}
		}
	}
	return false
}

// blockHasAwait returns true if the block contains any AwaitExpr (real or
// no-op). Used by tests that want to verify await-presence syntactically.
func blockHasAwait(b *Block) bool {
	if b == nil {
		return false
	}
	for _, s := range b.Stmts {
		if stmtHasAwait(s) {
			return true
		}
	}
	if b.Expr != nil && exprHasAwait(b.Expr) {
		return true
	}
	return false
}

func stmtHasAwait(s Stmt) bool {
	switch v := s.(type) {
	case *LetStmt:
		return v.Init != nil && exprHasAwait(v.Init)
	case *ExprStmt:
		return exprHasAwait(v.X)
	case *ReturnStmt:
		return v.Value != nil && exprHasAwait(v.Value)
	case *BreakStmt:
		return v.Value != nil && exprHasAwait(v.Value)
	case *AssignStmt:
		return exprHasAwait(v.Target) || exprHasAwait(v.Value)
	case *IfStmt:
		return exprHasAwait(v.Cond) || blockHasAwait(v.Then) || blockHasAwait(v.Else)
	case *WhileStmt:
		return exprHasAwait(v.Cond) || blockHasAwait(v.Body)
	case *LoopStmt:
		return blockHasAwait(v.Body)
	case *ForStmt:
		if v.Range != nil {
			return exprHasAwait(v.Range.Lo) || exprHasAwait(v.Range.Hi) || blockHasAwait(v.Body)
		}
		return exprHasAwait(v.Iter) || blockHasAwait(v.Body)
	case *MatchStmt:
		if exprHasAwait(v.Scrutinee) {
			return true
		}
		for _, a := range v.Arms {
			if blockHasAwait(a.Body) {
				return true
			}
		}
	}
	return false
}

func exprHasAwait(ex Expr) bool {
	if ex == nil {
		return false
	}
	switch v := ex.(type) {
	case *AwaitExpr:
		return true
	case *BinaryExpr:
		return exprHasAwait(v.L) || exprHasAwait(v.R)
	case *UnaryExpr:
		return exprHasAwait(v.X)
	case *CallExpr:
		for _, a := range v.Args {
			if exprHasAwait(a) {
				return true
			}
		}
	case *MethodCallExpr:
		if exprHasAwait(v.Recv) {
			return true
		}
		for _, a := range v.Args {
			if exprHasAwait(a) {
				return true
			}
		}
	case *FieldExpr:
		return exprHasAwait(v.Recv)
	case *IndexExpr:
		return exprHasAwait(v.Recv) || exprHasAwait(v.Idx)
	case *SliceExpr:
		return exprHasAwait(v.Recv) || exprHasAwait(v.Lo) || exprHasAwait(v.Hi) || exprHasAwait(v.Step)
	case *RefExpr:
		return exprHasAwait(v.Inner)
	case *DerefExpr:
		return exprHasAwait(v.Inner)
	case *ArrayLit:
		for _, el := range v.Elems {
			if exprHasAwait(el) {
				return true
			}
		}
	case *TupleLit:
		for _, el := range v.Elems {
			if exprHasAwait(el) {
				return true
			}
		}
	case *StructLit:
		for _, f := range v.Fields {
			if exprHasAwait(f.Value) {
				return true
			}
		}
	case *CastExpr:
		return exprHasAwait(v.X)
	case *CoerceExpr:
		// A coerced trailing expression still contains its awaits.
		return exprHasAwait(v.Inner)
	case *IfExpr:
		return exprHasAwait(v.Cond) || blockHasAwait(v.Then) || blockHasAwait(v.Else)
	case *BlockExpr:
		return blockHasAwait(v.Block)
	case *MatchExpr:
		if exprHasAwait(v.Scrutinee) {
			return true
		}
		for _, a := range v.Arms {
			if blockHasAwait(a.Body) {
				return true
			}
		}
	case *InterpExpr:
		for _, p := range v.Parts {
			if p.IsExpr && exprHasAwait(p.Expr) {
				return true
			}
		}
	case *BuiltinExpr:
		for _, a := range v.Args {
			if exprHasAwait(a) {
				return true
			}
		}
	}
	return false
}
