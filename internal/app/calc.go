package app

import (
	"math"
	"strconv"
	"strings"
)

// calculate is the value of a simple arithmetic expression typed into the
// launcher (numbers, + - * / % ^, parentheses), formatted as the launcher
// shows and copies it. ok is false for anything else, a bare number
// included: only a calculation answers.
func calculate(expr string) (string, bool) {
	expr = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(expr), "="))
	if expr == "" || !strings.ContainsAny(expr, "0123456789") || strings.Trim(expr, "0123456789.,_ ()+-*/%^×÷") != "" {
		return "", false
	}
	p := calcParser{src: strings.NewReplacer("×", "*", "÷", "/", ",", "", "_", "").Replace(expr)}
	v := p.sum()
	p.space()
	if p.err || p.pos != len(p.src) || p.ops == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return "", false
	}
	// Twelve significant digits hide binary rounding (0.1+0.2 is 0.3).
	v, _ = strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	if v == 0 {
		v = 0 // no "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64), true
}

// calcParser reads an expression by precedence: sum, then product, then
// power (right-associative), then a signed number or a parenthesized sum.
type calcParser struct {
	src string
	pos int
	ops int // binary operators read: "42" is not a calculation
	err bool
}

func (p *calcParser) space() {
	for p.pos < len(p.src) && p.src[p.pos] == ' ' {
		p.pos++
	}
}

func (p *calcParser) peek() byte {
	p.space()
	if p.pos < len(p.src) {
		return p.src[p.pos]
	}
	return 0
}

func (p *calcParser) sum() float64 {
	v := p.product()
	for {
		switch p.peek() {
		case '+':
			p.pos++
			p.ops++
			v += p.product()
		case '-':
			p.pos++
			p.ops++
			v -= p.product()
		default:
			return v
		}
	}
}

func (p *calcParser) product() float64 {
	v := p.power()
	for {
		op := p.peek()
		if op != '*' && op != '/' && op != '%' {
			return v
		}
		p.pos++
		p.ops++
		r := p.power()
		switch {
		case op == '*':
			v *= r
		case r == 0:
			p.err = true
			return 0
		case op == '/':
			v /= r
		default:
			v = math.Mod(v, r)
		}
	}
}

func (p *calcParser) power() float64 {
	v := p.unary()
	if p.peek() == '^' {
		p.pos++
		p.ops++
		v = math.Pow(v, p.power())
	}
	return v
}

func (p *calcParser) unary() float64 {
	switch p.peek() {
	case '-':
		p.pos++
		return -p.unary()
	case '+':
		p.pos++
		return p.unary()
	case '(':
		p.pos++
		v := p.sum()
		if p.peek() != ')' {
			p.err = true
			return 0
		}
		p.pos++
		return v
	}
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
		p.pos++
	}
	v, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		p.err = true
	}
	return v
}
