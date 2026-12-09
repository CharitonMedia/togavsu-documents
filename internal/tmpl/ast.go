package tmpl

// The syntax tree. Every node keeps its source offsets (Start, End: bytes in the
// normalized source, end exclusive); Template.Pos turns an offset into a line, column,
// segment and offset within the segment.

// Node is a statement: text, an output, or a block.
type Node interface{ node() }

// Expr is an expression.
type Expr interface{ expr() }

// Span is a node's place in the source.
type Span struct{ Start, End int }

// TextNode is template text after whitespace control.
type TextNode struct {
	Span
	Text string
}

// OutputNode is {{ expression }}. Span covers the whole tag.
type OutputNode struct {
	Span
	X Expr
}

// SlotNode is {{slot:name}}, read only when Options.Slots is on. The caller fills slots
// before rendering; rendering one that is still there is an error.
type SlotNode struct {
	Span
	Name string
}

// IfBranch is the if or one elif of an if block.
type IfBranch struct {
	Tag  Span // the {% if %} or {% elif %} tag
	Cond Expr
	Body []Node
}

// IfNode is {% if %} ... {% elif %} ... {% else %} ... {% endif %}.
type IfNode struct {
	Span                // from the if tag through the endif tag
	Branches []IfBranch // the if, then each elif
	ElseTag  *Span      // nil when there is no else
	Else     []Node
	EndTag   Span
}

// ForNode is {% for target in iter %} ... {% else %} ... {% endfor %}.
type ForNode struct {
	Span
	Tag     Span     // the for tag
	Targets []string // one name, or several for unpacking
	Iter    Expr
	Body    []Node
	ElseTag *Span
	Else    []Node
	EndTag  Span
}

// SetNode is {% set name = expr %}, {% set a, b = expr %} or {% set ns.attr = expr %}.
type SetNode struct {
	Span
	Targets []string // names; one entry when NSAttr is set
	NSAttr  string   // attribute name for a namespace assignment
	Value   Expr
}

func (*TextNode) node()   {}
func (*OutputNode) node() {}
func (*SlotNode) node()   {}
func (*IfNode) node()     {}
func (*ForNode) node()    {}
func (*SetNode) node()    {}

// Const is a literal: string, integer, decimal, true, false or none.
type Const struct {
	Span
	Value Value
}

// Name reads a variable.
type Name struct {
	Span
	Name string
}

// ListLit is [a, b].
type ListLit struct {
	Span
	Items []Expr
}

// TupleLit is (a, b) or a, b.
type TupleLit struct {
	Span
	Items []Expr
}

// Getattr is x.name.
type Getattr struct {
	Span
	X    Expr
	Attr string
}

// Getitem is x[index] or x.0.
type Getitem struct {
	Span
	X     Expr
	Index Expr
}

// SliceExpr is start:stop:step inside [ ]; nil parts are left out.
type SliceExpr struct {
	Span
	Start, Stop, Step Expr
}

// Unary is -x, +x or not x.
type Unary struct {
	Span
	Op string // "-", "+", "not"
	X  Expr
}

// Binary is x op y for + - * / // % ** and or.
type Binary struct {
	Span
	Op   string
	X, Y Expr
}

// Concat is a ~ b ~ c.
type Concat struct {
	Span
	Items []Expr
}

// CompareOp is one link of a comparison chain.
type CompareOp struct {
	Op string // "==", "!=", "<", ">", "<=", ">=", "in", "not in"
	Y  Expr
}

// Compare is x op y [op z ...], chained as Python chains it.
type Compare struct {
	Span
	X   Expr
	Ops []CompareOp
}

// CondExpr is a if cond else b; Else is nil when left out.
type CondExpr struct {
	Span
	Cond, Then, Else Expr
}

// Kwarg is name=value in a call.
type Kwarg struct {
	Name  string
	Value Expr
}

// Filter is x|name(args).
type Filter struct {
	Span
	X      Expr
	Name   string
	Args   []Expr
	Kwargs []Kwarg
}

// Test is x is name(args), or x is not name when Negated.
type Test struct {
	Span
	X       Expr
	Name    string
	Args    []Expr
	Negated bool
}

// Call is f(args): a string method or namespace().
type Call struct {
	Span
	Fn     Expr
	Args   []Expr
	Kwargs []Kwarg
}

func (*Const) expr()     {}
func (*Name) expr()      {}
func (*ListLit) expr()   {}
func (*TupleLit) expr()  {}
func (*Getattr) expr()   {}
func (*Getitem) expr()   {}
func (*SliceExpr) expr() {}
func (*Unary) expr()     {}
func (*Binary) expr()    {}
func (*Concat) expr()    {}
func (*Compare) expr()   {}
func (*CondExpr) expr()  {}
func (*Filter) expr()    {}
func (*Test) expr()      {}
func (*Call) expr()      {}

func spanOf(e Expr) Span {
	switch x := e.(type) {
	case *Const:
		return x.Span
	case *Name:
		return x.Span
	case *ListLit:
		return x.Span
	case *TupleLit:
		return x.Span
	case *Getattr:
		return x.Span
	case *Getitem:
		return x.Span
	case *SliceExpr:
		return x.Span
	case *Unary:
		return x.Span
	case *Binary:
		return x.Span
	case *Concat:
		return x.Span
	case *Compare:
		return x.Span
	case *CondExpr:
		return x.Span
	case *Filter:
		return x.Span
	case *Test:
		return x.Span
	case *Call:
		return x.Span
	}
	return Span{}
}

// pathOf is the dotted name an expression reads, such as "client.full_name", or "" when
// it isn't a plain name and attribute chain.
func pathOf(e Expr) string {
	switch x := e.(type) {
	case *Name:
		return x.Name
	case *Getattr:
		if p := pathOf(x.X); p != "" {
			return p + "." + x.Attr
		}
	case *Getitem:
		if p := pathOf(x.X); p != "" {
			if c, ok := x.Index.(*Const); ok {
				switch v := c.Value.(type) {
				case string:
					return p + "." + v
				case int64:
					return p + "[" + itoa(v) + "]"
				}
			}
			return p + "[...]"
		}
	}
	return ""
}
