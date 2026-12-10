package interpreter

import "bwaaaa/bwaaaa/ast"
import "errors"
import "fmt"

type Interpreter struct {
	env *Env
}

func New(coreEnv map[string]*Thunk) *Interpreter {
	ip := Interpreter{env: &Env{parent: nil, vars: coreEnv}}
	return &ip
}

type Thunk struct {
	expr ast.Expr
	env *Env
	evaluated bool
	evaluating bool
	value any
}

func NewThunkEvaluated(value any) *Thunk {
	return &Thunk{
		env: nil,
		evaluated: true,
		evaluating: false,
		value: value,
	}
}

type Env struct {
	parent *Env
	vars map[string]*Thunk
}

func NewEnv(parent *Env) *Env {
	return &Env{parent: parent, vars: make(map[string]*Thunk)}
}

func (env *Env) Get(key string) (*Thunk, error) {
	for env != nil {
		if (*env).vars[key] != nil {
			return (*env).vars[key], nil
		}
		env = (*env).parent
	}
	return nil, errors.New("undefined variable: " + key)
}

func (env *Env) Set(key string, thunk *Thunk) error {
	_, exists := (*env).vars[key]
	if exists {
		return errors.New("redefined variable: " + key)
	}
	(*env).vars[key] = thunk
	return nil
}

type FnDef struct {
	argName string
	env *Env
	body ast.Expr
}

type FnDefAttrsArg struct {
	name string
	defaultVal *Thunk
}

type FnDefAttrs struct {
	items []FnDefAttrsArg
	ignoreExtraAttrs bool
	bind *string
	env *Env
	body ast.Expr
}

type FnDefExternal struct {
	fn func(ip *Interpreter, arg *Thunk, callsite *ast.LocationInfo) (any, error)
}

func NewFnDefExternal(fn func(ip *Interpreter, arg *Thunk, callsite *ast.LocationInfo) (any, error)) FnDefExternal {
	return FnDefExternal{fn: fn}
}

func (ip *Interpreter) Eval(expr ast.Expr) (any, error) {
	return ip.evalForce(expr, ip.env)
}

func (ip *Interpreter) EvalLazy(expr ast.Expr) (any, error) {
	return ip.eval(expr, ip.env)
}

func (ip *Interpreter) Force(thunk *Thunk) (any, error) {
	return ip.force(thunk)
}

func (ip *Interpreter) FnCall(fn any, arg *Thunk, callsite *ast.LocationInfo) (any, error) {
	return ip.fnCall(fn, arg, callsite)
}

func (ip *Interpreter) eval(expr ast.Expr, env *Env) (any, error) {
	switch node := expr.(type) {
	case ast.LetIn:
		newEnv := NewEnv(env)
		for _, v := range node.Vars {
			// TODO: detect redefinitions of same name
			newEnv.Set(v.Name, &Thunk{
				expr: v.Value,
				env: newEnv,
				evaluated: false,
				evaluating: false,
				value: nil,
			})
		}
		return &Thunk{
			expr: node.In,
			env: newEnv,
			evaluated: false,
			evaluating: false,
			value: nil,
		}, nil
	case ast.Identifier:
		return env.Get(node.Value)
	case ast.String:
		return node.Value, nil
	case ast.Boolean:
		return node.Value, nil
	case ast.Null:
		return nil, nil
	case ast.Integer:
		return node.Value, nil
	case ast.Float:
		return node.Value, nil
	case ast.Attrset:
		attrsEnv := env
		if node.Recursive {
			attrsEnv = NewEnv(env)
		}
		items := make(map[string]*Thunk)
		for _, it := range node.Items {
			var name string
			if identifier, isIdentifier := it.Name.(ast.Identifier); isIdentifier {
				name = identifier.Value
			} else {
				val, err := ip.evalForce(it.Name, env)
				if err != nil {
					return val, err
				}
				if got, isString := val.(string); !isString {
					return nil, fmt.Errorf("attrset name expected string, got %T", val)
				} else {
					name = got
				}
			}

			valThunk := &Thunk{
				expr: it.Value,
				env: attrsEnv,
				evaluated: false,
				evaluating: false,
				value: nil,
			}

			if node.Recursive {
				attrsEnv.Set(name, valThunk)
			}

			if items[name] != nil {
				return nil, fmt.Errorf("attrset key %s repeated", name)
			}
			items[name] = valThunk
		}
		return items, nil
	case ast.List:
		items := []*Thunk{}
		for _, it := range node.Items {
			items = append(
				items,
				&Thunk{
					expr: it,
					env: env,
					evaluated: false,
					evaluating: false,
					value: nil,
				},
			)
		}
		return items, nil
	case ast.AttrGet:
		lhs, err := ip.evalForce(node.Lhs, env)
		if err != nil {
			return lhs, err
		}
		attrset, isAttrset := lhs.(map[string]*Thunk)
		if !isAttrset {
			return attrset, fmt.Errorf("expected attrset for AttrGet lhs, got %T", lhs)
		}
		val := attrset[node.Attr]
		if val == nil {
			return attrset, fmt.Errorf("attribute %s not in attrset", node.Attr)
		}
		return val, nil
	case ast.FnCall:
		// prepare call
		callsite := node.Loc()
		fn, err := ip.evalForce(node.Fn, env)
		if err != nil {
			return fn, err
		}
		arg := &Thunk{
			expr: node.Arg,
			env: env,
			evaluated: false,
			evaluating: false,
			value: nil,
		}
		// actually call
		return ip.fnCall(fn, arg, &callsite)
	case ast.Lambda:
		arg, isIdent := node.Arg.(ast.Identifier)
		if isIdent {
			return FnDef{
				argName: arg.Value,
				env: env,
				body: node.Body,
			}, nil
		}
		aarg, isAttrsetLambdaArg := node.Arg.(ast.AttrsetLambdaArg)
		if isAttrsetLambdaArg {
			items := []FnDefAttrsArg{}
			for _, i := range aarg.Items {
				var defaultVal *Thunk = nil
				if i.HasDefault {
					defaultVal = &Thunk{
						expr: i.Default,
						env: env,
						evaluated: false,
						evaluating: false,
						value: nil,
					}
				}
				items = append(items, FnDefAttrsArg{
					name: i.Name,
					defaultVal: defaultVal,
				})
			}
			var bind *string = nil
			if aarg.HasBind {
				bind = &aarg.Bind
			}
			return FnDefAttrs{
				items: items,
				ignoreExtraAttrs: aarg.IgnoreExtraAttrs,
				bind: bind,
				env: env,
				body: node.Body,
			}, nil
		}
		return arg, fmt.Errorf("expected Identifier or AttrsetLambdaArg for lambda arg, got %T", node.Arg)
	case ast.UnaryOp:
		rhs, err := ip.evalForce(node.Rhs, env)
		if err != nil {
			return rhs, err
		}
		switch rhs := rhs.(type) {
		case bool:
			switch node.Op {
			case ast.UnaryOpBoolInvert:
				return !rhs, nil
			}
		case int64:
			switch node.Op {
			case ast.UnaryOpNegate:
				return -rhs, nil
			}
		}
		return nil, fmt.Errorf("Could not perform UnaryOp %v with %T", node.Op, rhs)
	case ast.BinOp:
		lhsF, err := ip.evalForce(node.Lhs, env)
		if err != nil {
			return nil, err
		}

		// fast path for boolean operators (no need to eval rhs)
		if lhs, ok := lhsF.(bool); ok {
			switch node.Op {
			case ast.BinOpBoolAnd:
				if !lhs {
					return false, nil
				}
			case ast.BinOpBoolOr:
				if lhs {
					return true, nil
				}
			}
		}

		rhsF, err := ip.evalForce(node.Rhs, env)
		if err != nil {
			return nil, err
		}

		// null comparisons
		if lhsF == nil || rhsF == nil {
			switch node.Op {
			case ast.BinOpEq:
				return lhsF == rhsF, nil
			case ast.BinOpNeq:
				return lhsF != rhsF, nil
			}
		}

		// FIXME: draw the rest of the fucking owl
		switch lhs := lhsF.(type) {
		case string:
			rhs, ok := rhsF.(string)
			if !ok {
				break
			}
			switch node.Op {
			case ast.BinOpAdd:
				return lhs + rhs, nil
			case ast.BinOpEq:
				return lhs == rhs, nil
			case ast.BinOpNeq:
				return lhs != rhs, nil
			}
		case int64:
			rhs, ok := rhsF.(int64)
			if !ok {
				break
			}
			switch node.Op {
			case ast.BinOpAdd:
				return lhs + rhs, nil
			case ast.BinOpSub:
				return lhs - rhs, nil
			case ast.BinOpMul:
				return lhs * rhs, nil
			case ast.BinOpDiv:
				return lhs / rhs, nil
			case ast.BinOpMod:
				return lhs % rhs, nil
			case ast.BinOpLt:
				return lhs < rhs, nil
			case ast.BinOpLtEq:
				return lhs <= rhs, nil
			case ast.BinOpGt:
				return lhs > rhs, nil
			case ast.BinOpGtEq:
				return lhs >= rhs, nil
			case ast.BinOpEq:
				return lhs == rhs, nil
			case ast.BinOpNeq:
				return lhs != rhs, nil
			}
		case bool:
			rhs, ok := rhsF.(bool)
			if !ok {
				break
			}
			switch node.Op {
			case ast.BinOpEq:
				return lhs == rhs, nil
			case ast.BinOpNeq:
				return lhs != rhs, nil
			case ast.BinOpBoolAnd:
				return lhs && rhs, nil
			case ast.BinOpBoolOr:
				return lhs || rhs, nil
			}
		case []*Thunk:
			if node.Op != ast.BinOpAdd {
				break
			}
			rhs, ok := rhsF.([]*Thunk)
			if !ok {
				break
			}
			lnew := []*Thunk{}
			lnew = append(lnew, lhs...)
			lnew = append(lnew, rhs...)
			return lnew, nil
		case map[string]*Thunk:
			if node.Op != ast.BinOpAdd {
				break
			}
			rhs, ok := rhsF.(map[string]*Thunk)
			if !ok {
				break
			}
			lnew := make(map[string]*Thunk)
			for k, v := range lhs {
				lnew[k] = v
			}
			for k, v := range rhs {
				lnew[k] = v
			}
			return lnew, nil
		}
		return nil, fmt.Errorf("Could not perform BinOp %v with %T and %T", node.Op, lhsF, rhsF)
	case ast.IfThenElse:
		// eval the if
		condValT, err := ip.evalForce(node.If, env)
		if err != nil {
			return condValT, err
		}
		condVal, ok := condValT.(bool)
		if !ok {
			return nil, fmt.Errorf("expected boolean for IfThenElse condition, got %T", condValT)
		}
		var exp ast.Expr
		if condVal {
			exp = node.Then
		} else {
			exp = node.Else
		}
		return &Thunk{
			expr: exp,
			env: env,
			evaluated: false,
			evaluating: false,
			value: nil,
		}, nil
	default:
		return nil, errors.New("unknown node: " + node.Dump(0, 2))
	}
}

func (ip *Interpreter) evalForce(expr ast.Expr, env *Env) (any, error) {
	val, err := ip.eval(expr, env)
	if err != nil {
		return val, err
	}
	val, err = ip.force(val)
	if err != nil {
		return val, err
	}
	return val, nil
}

func (ip *Interpreter) force(val any) (any, error) {
	thunk, isThunk := val.(*Thunk)
	if !isThunk {
		return val, nil
	}

	if !thunk.evaluated {
		if thunk.evaluating {
			return nil, fmt.Errorf("infinite recursion encountered evaluating: %s", thunk.expr.Dump(0, 2))
		}
		thunk.evaluating = true
		val, err := ip.eval(thunk.expr, thunk.env)
		if err != nil {
			thunk.evaluating = false
			return val, err
		}
		val, err = ip.force(val)
		if err != nil {
			thunk.evaluating = false
			return val, err
		}
		thunk.value = val
		thunk.evaluated = true
		thunk.evaluating = false
	}
	return thunk.value, nil
}

func (ip *Interpreter) fnCall(fn any, arg *Thunk, callsite *ast.LocationInfo) (any, error) {
	fnDef, isFnDef := fn.(FnDef)
	if isFnDef {
		callEnv := NewEnv(fnDef.env)
		callEnv.Set(fnDef.argName, arg)
		return &Thunk{
			expr: fnDef.body,
			env: callEnv,
			evaluated: false,
			evaluating: false,
			value: nil,
		}, nil
	}
	fnDefAttrs, isFnDefAttrs := fn.(FnDefAttrs)
	if isFnDefAttrs {
		callEnv := NewEnv(fnDefAttrs.env)
		// grab the arg and verify it's actually an attrset like we expect :)
		argVal, err := ip.force(arg)
		if err != nil {
			return nil, err
		}
		argAttrs, isArgValAttrs := argVal.(map[string]*Thunk)
		if !isArgValAttrs {
			return nil, fmt.Errorf("expected attrset as function call arg, got %T", argVal)
		}
		// grab each arg and handle defaults
		for _, i := range fnDefAttrs.items {
			var argVal *Thunk = nil
			if val, exists := argAttrs[i.name]; exists {
				argVal = val
			}
			if argVal == nil && i.defaultVal != nil {
				argVal = i.defaultVal
			}
			if argVal == nil {
				return nil, fmt.Errorf("attrset function call missing argument %s", i.name)
			}
			callEnv.Set(i.name, argVal)
		}
		// {...}@args syntax (binds the incoming attrset)
		if fnDefAttrs.bind != nil {
			callEnv.Set(*fnDefAttrs.bind, arg)
		}
		// check there's no extra attributes if we have to
		if !fnDefAttrs.ignoreExtraAttrs {
			for name := range argAttrs {
				found := false
				for _, i := range fnDefAttrs.items {
					if i.name == name {
						found = true
						break
					}
				}
				if !found {
					return nil, fmt.Errorf("attrset function call with extra attribute %s", name)
				}
			}
		}
		return &Thunk{
			expr: fnDefAttrs.body,
			env: callEnv,
			evaluated: false,
			evaluating: false,
			value: nil,
		}, nil
	}
	fnDefExternal, ExFnDefExternal := fn.(FnDefExternal)
	if ExFnDefExternal {
		return fnDefExternal.fn(ip, arg, callsite)
	}
	attrs, ok := fn.(map[string]*Thunk)
	if ok {
		if functorT, ok := attrs["__functor"]; ok {
			functor, err := ip.force(functorT)
			if err != nil {
				return nil, err
			}
			nextFnT, err := ip.fnCall(functor, NewThunkEvaluated(attrs), callsite)
			if err != nil {
				return nil, err
			}
			nextFn, err := ip.force(nextFnT)
			if err != nil {
				return nil, err
			}
			return ip.fnCall(nextFn, arg, callsite)
		}
	}
	return nil, fmt.Errorf("expected FnDef, FnDefAttrs, FnDefExternal or attrset with __functor for fnCall, got %T", fn)
}
