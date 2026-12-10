package ast

import "strconv"
import "strings"
import "fmt"

type LocationInfo struct {
	File string // source file, may be "" in case it's unknown
	Line int
	Col int
}

func (i LocationInfo) String() string {
	if i.File == "" {
		return fmt.Sprintf("?:%d:%d", i.Line, i.Col)
	}
	return fmt.Sprintf("%s:%d:%d", i.File, i.Line, i.Col)
}

func (i LocationInfo) Loc() LocationInfo {
	return i
}

type Expr interface {
	Loc() LocationInfo
	Dump(indent int, indentIncrement int) string
}

func indentString(indent int) string {
	return strings.Repeat(" ", indent)
}

type BinOpType int

const (
	BinOpAdd BinOpType = iota
	BinOpSub
	BinOpMul
	BinOpDiv
	BinOpMod
	BinOpLt
	BinOpLtEq
	BinOpGt
	BinOpGtEq
	BinOpEq
	BinOpNeq
	BinOpBoolAnd
	BinOpBoolOr
)

type BinOp struct {
	LocationInfo
	Op BinOpType
	Lhs Expr
	Rhs Expr
}

func (x BinOp) Dump(indent int, indentIncrement int) string {
	var op string
	switch x.Op {
	case BinOpAdd:
		op = "+"
	case BinOpSub:
		op = "-"
	case BinOpMul:
		op = "*"
	case BinOpDiv:
		op = "/"
	case BinOpMod:
		op = "%"
	case BinOpLt:
		op = "<"
	case BinOpLtEq:
		op = "<="
	case BinOpGt:
		op = ">"
	case BinOpGtEq:
		op = ">="
	case BinOpEq:
		op = "=="
	case BinOpNeq:
		op = "!="
	}
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(BinOp " + op + "\n" +
			x.Lhs.Dump(idn, indentIncrement) + "\n" + 
			x.Rhs.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type UnaryOpType int

const (
	UnaryOpBoolInvert UnaryOpType = iota
	UnaryOpNegate
)

type UnaryOp struct {
	LocationInfo
	Op UnaryOpType
	Rhs Expr
}

func (x UnaryOp) Dump(indent int, indentIncrement int) string {
	var op string
	switch x.Op {
	case UnaryOpBoolInvert:
		op = "!"
	case UnaryOpNegate:
		op = "-"
	}
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(UnaryOp " + op + "\n" +
			x.Rhs.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type FnCall struct {
	LocationInfo
	Fn Expr
	Arg Expr
}

func (x FnCall) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(FnCall\n" +
			x.Fn.Dump(idn, indentIncrement) + "\n" + 
			x.Arg.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type AttrGet struct {
	LocationInfo
	Lhs Expr
	Attr string
}

func (x AttrGet) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(AttrGet\n" +
			x.Lhs.Dump(idn, indentIncrement) + "\n" + 
			indentString(idn) + "(Attr " + x.Attr + ")\n" +
			ids + ")"
}

type IfThenElse struct {
	LocationInfo
	If Expr
	Then Expr
	Else Expr
}

func (x IfThenElse) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(IfThenElse\n" +
			x.If.Dump(idn, indentIncrement) + "\n" + 
			x.Then.Dump(idn, indentIncrement) + "\n" +
			x.Else.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type LetInVar struct {
	LocationInfo
	Name string
	Value Expr
}

type LetIn struct {
	LocationInfo
	Vars []LetInVar
	In Expr
}

func (x LetIn) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	vars := ""
	for _, v := range x.Vars {
		vars += indentString(idn) + "(Var " + v.Name + "\n" +
				v.Value.Dump(idn + indentIncrement, indentIncrement) + "\n" +
				indentString(idn) + ")\n"
	}
	return ids + "(LetIn\n" +
			vars +
			x.In.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type WithIn struct {
	LocationInfo
	With Expr
	In Expr
}

func (x WithIn) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(WithIn\n" +
			x.With.Dump(idn, indentIncrement) + "\n" + 
			x.In.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type List struct {
	LocationInfo
	Items []Expr
}

func (x List) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	items := ""
	for _, v := range x.Items {
		items += v.Dump(idn, indentIncrement) + "\n"
	}
	return ids + "(List\n" +
			items +
			ids + ")"
}

type AttrsetItem struct {
	LocationInfo
	Name Expr
	Value Expr
}

type Attrset struct {
	LocationInfo
	Items []AttrsetItem
	Recursive bool
}

func (x Attrset) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	items := ""
	for _, v := range x.Items {
		items += indentString(idn) + "(Attr\n" +
				v.Name.Dump(idn + indentIncrement, indentIncrement) + "\n" +
				v.Value.Dump(idn + indentIncrement, indentIncrement) + "\n" +
				indentString(idn) + ")\n"
	}
	note := ""
	if x.Recursive {
		note = " (recursive)"
	}
	return ids + "(Attrset" + note + "\n" +
			items +
			ids + ")"
}

type Lambda struct {
	LocationInfo
	Arg Expr
	Body Expr
}

func (x Lambda) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	return ids + "(Lambda\n" +
			x.Arg.Dump(idn, indentIncrement) + "\n" +
			x.Body.Dump(idn, indentIncrement) + "\n" +
			ids + ")"
}

type AttrsetLambdaArgItem struct {
	LocationInfo
	Name string
	HasDefault bool
	Default Expr
}

type AttrsetLambdaArg struct {
	LocationInfo
	Items []AttrsetLambdaArgItem
	IgnoreExtraAttrs bool
	HasBind bool
	Bind string
}

func (x AttrsetLambdaArg) Dump(indent int, indentIncrement int) string {
	ids := indentString(indent)
	idn := indent + indentIncrement
	items := ""
	for _, v := range x.Items {
		if v.HasDefault {
			items += indentString(idn) + "(AttrsetLambdaArgItem (with default) " + v.Name + "\n" +
				v.Default.Dump(idn + indentIncrement, indentIncrement) + "\n" +
				indentString(idn) + ")\n"
		} else {
			items += indentString(idn) + "(AttrsetLambdaArgItem " + v.Name + ")\n"
		}
	}
	note := ""
	if x.IgnoreExtraAttrs {
		note = " (ignores extra attributes)"
	}
	if x.HasBind {
		note = " (binds to " + x.Bind + ")"
	}
	return ids + "(AttrsetLambdaArg" + note + "\n" +
			items +
			ids + ")"
}

// basic types
type String struct {
	LocationInfo
	Value string
}

func (x String) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(String \"" + x.Value + "\")"
}

type Identifier struct {
	LocationInfo
	Value string
}

func (x Identifier) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(Identifier '" + x.Value + "')"
}

type Integer struct {
	LocationInfo
	Value int64
}

func (x Integer) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(Integer " + strconv.FormatInt(x.Value, 10) + ")"
}

type Float struct {
	LocationInfo
	Value float64
}

func (x Float) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(Float " + strconv.FormatFloat(x.Value, 'f', -1, 64) + ")"
}

type Boolean struct {
	LocationInfo
	Value bool
}

func (x Boolean) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(Boolean " + strconv.FormatBool(x.Value)  + ")"
}

type Null struct {
	LocationInfo
}

func (x Null) Dump(indent int, indentIncrement int) string {
	return indentString(indent) + "(Null)"
}
