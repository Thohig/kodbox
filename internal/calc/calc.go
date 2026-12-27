// Package calc räknar ut uttryck som "1250 * 1,25" från chatten. Det
// förstår bara matematik, så inget som skrivs kan göra något annat.
//
// Tal är exakta bråk, så att 0,1 + 0,2 blir 0,3 och stora heltal får alla
// siffror. Bara funktioner som roten ur ger ett avrundat värde.
package calc

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

var (
	ErrSyntax = errors.New("det gick inte att räkna ut. Skriv till exempel /räkna (12 + 3) * 1,25")
	ErrZero   = errors.New("det går inte att dela med noll")
	ErrDomain = errors.New("det har inget svar bland de vanliga talen")
	ErrBig    = errors.New("talet blir för stort")
)

const (
	maxBits      = 20000 // så långa får täljaren och nämnaren bli
	maxFactorial = 1000
	maxDepth     = 100
	digits       = 12 // siffror i ett avrundat svar
	wholeDigits  = 40 // så långa heltal visas med alla siffror
)

// Eval räknar ut uttrycket. Svaret börjar med = när det är exakt och
// med ≈ när det är avrundat.
func Eval(text string) (string, error) {
	p := &parser{in: []rune(strings.ToLower(text))}
	v, _, err := p.sum()
	if err != nil {
		return "", err
	}
	if p.peek() != 0 {
		return "", ErrSyntax
	}
	return format(v), nil
}

type parser struct {
	in    []rune
	at    int
	depth int
}

// peek är nästa tecken efter eventuella mellanslag, 0 vid slutet.
func (p *parser) peek() rune {
	for p.at < len(p.in) && unicode.IsSpace(p.in[p.at]) {
		p.at++
	}
	if p.at == len(p.in) {
		return 0
	}
	return p.in[p.at]
}

// take läser token om det står härnäst. Ett ord måste sluta där.
func (p *parser) take(token string) bool {
	p.peek()
	t := []rune(token)
	end := p.at + len(t)
	if end > len(p.in) || string(p.in[p.at:end]) != token {
		return false
	}
	if unicode.IsLetter(t[0]) && end < len(p.in) && unicode.IsLetter(p.in[end]) {
		return false
	}
	p.at = end
	return true
}

func checked(v *big.Rat) (*big.Rat, error) {
	if v.Num().BitLen() > maxBits || v.Denom().BitLen() > maxBits {
		return nil, ErrBig
	}
	return v, nil
}

// sum är plus och minus. Svaret säger också om uttrycket är ett ensamt
// procenttal: 200 + 25% är 250.
func (p *parser) sum() (*big.Rat, bool, error) {
	if p.depth++; p.depth > maxDepth {
		return nil, false, ErrSyntax
	}
	defer func() { p.depth-- }()
	v, percent, err := p.product()
	for err == nil {
		minus := p.take("-") || p.take("−")
		if !minus && !p.take("+") {
			return v, percent, nil
		}
		var w *big.Rat
		var part bool
		if w, part, err = p.product(); err != nil {
			break
		}
		if part && !percent {
			w = new(big.Rat).Mul(v, w)
		}
		if percent = percent && part; minus {
			v, err = checked(new(big.Rat).Sub(v, w))
		} else {
			v, err = checked(new(big.Rat).Add(v, w))
		}
	}
	return nil, false, err
}

func (p *parser) product() (*big.Rat, bool, error) {
	v, percent, err := p.sign()
	for err == nil {
		op := 0
		switch {
		case p.take("*"), p.take("×"), p.take("·"), p.take("av"):
			op = '*'
		case p.take("/"), p.take("÷"), p.take(":"):
			op = '/'
		case p.take("mod"):
			op = 'm'
		default:
			return v, percent, nil
		}
		var w *big.Rat
		if w, _, err = p.sign(); err != nil {
			break
		}
		percent = false
		if op != '*' && w.Sign() == 0 {
			return nil, false, ErrZero
		}
		switch op {
		case '*':
			v, err = checked(new(big.Rat).Mul(v, w))
		case '/':
			v, err = checked(new(big.Rat).Quo(v, w))
		default:
			if !v.IsInt() || !w.IsInt() {
				return nil, false, ErrDomain
			}
			// Som i Python: svaret har samma tecken som w.
			m := new(big.Int).Rem(v.Num(), w.Num())
			if m.Sign() != 0 && m.Sign() != w.Sign() {
				m.Add(m, w.Num())
			}
			v = new(big.Rat).SetInt(m)
		}
	}
	return nil, false, err
}

func (p *parser) sign() (*big.Rat, bool, error) {
	if p.depth++; p.depth > maxDepth {
		return nil, false, ErrSyntax
	}
	defer func() { p.depth-- }()
	if p.take("-") || p.take("−") {
		v, percent, err := p.sign()
		if err != nil {
			return nil, false, err
		}
		return new(big.Rat).Neg(v), percent, nil
	}
	if p.take("+") {
		return p.sign()
	}
	return p.power()
}

func (p *parser) power() (*big.Rat, bool, error) {
	v, percent, err := p.postfix()
	if err != nil || !(p.take("**") || p.take("^")) {
		return v, percent, err
	}
	w, _, err := p.sign() // från höger: 2^3^2 är 2^9
	if err != nil {
		return nil, false, err
	}
	v, err = pow(v, w)
	return v, false, err
}

func pow(v, w *big.Rat) (*big.Rat, error) {
	if v.Sign() == 0 && w.Sign() < 0 {
		return nil, ErrZero
	}
	if !w.IsInt() {
		if v.Sign() < 0 {
			return nil, ErrDomain
		}
		a, _ := v.Float64()
		b, _ := w.Float64()
		return fromFloat(math.Pow(a, b))
	}
	if one := big.NewRat(1, 1); v.Cmp(one) == 0 {
		return one, nil
	}
	if !w.Num().IsInt64() || w.Num().BitLen() > 20 {
		if v.Sign() == 0 {
			return new(big.Rat), nil
		}
		return nil, ErrBig
	}
	n := w.Num().Int64()
	size := int64(max(v.Num().BitLen(), v.Denom().BitLen()))
	exp := n
	if exp < 0 {
		exp = -exp
	}
	if v.Sign() != 0 && (size-1)*exp > maxBits {
		return nil, ErrBig
	}
	e := big.NewInt(exp)
	num, den := new(big.Int).Exp(v.Num(), e, nil), new(big.Int).Exp(v.Denom(), e, nil)
	if n < 0 {
		num, den = den, num
	}
	return checked(new(big.Rat).SetFrac(num, den))
}

func (p *parser) postfix() (*big.Rat, bool, error) {
	v, err := p.atom()
	percent := false
	for err == nil {
		switch {
		case p.take("%"):
			v, percent = new(big.Rat).Quo(v, big.NewRat(100, 1)), true
		case p.take("!"):
			if !v.IsInt() || v.Sign() < 0 {
				return nil, false, ErrDomain
			}
			if v.Num().BitLen() > 20 || v.Num().Int64() > maxFactorial {
				return nil, false, ErrBig
			}
			v, percent = new(big.Rat).SetInt(new(big.Int).MulRange(1, v.Num().Int64())), false
		default:
			return v, percent, nil
		}
	}
	return nil, false, err
}

func degrees(f func(float64) float64) func(float64) float64 {
	return func(x float64) float64 { return f(x * math.Pi / 180) }
}

var functions = map[string]func(float64) float64{
	"sqrt": math.Sqrt, "roten": math.Sqrt, "ln": math.Log, "log": math.Log10,
	"sin": degrees(math.Sin), "cos": degrees(math.Cos), "tan": degrees(math.Tan),
}

func (p *parser) atom() (*big.Rat, error) {
	switch r := p.peek(); {
	case r == '(':
		return p.group()
	case r >= '0' && r <= '9' || r == ',' || r == '.':
		return p.number()
	case r == '√':
		p.at++
		v, err := p.atom()
		if err != nil {
			return nil, err
		}
		return apply(math.Sqrt, v)
	case unicode.IsLetter(r) || r == 'π':
		start := p.at
		for p.at < len(p.in) && unicode.IsLetter(p.in[p.at]) {
			p.at++
		}
		name := string(p.in[start:p.at])
		switch name {
		case "pi", "π":
			return fromFloat(math.Pi)
		case "e":
			return fromFloat(math.E)
		}
		f, known := functions[name]
		if name != "abs" && name != "avrunda" && !known || p.peek() != '(' {
			return nil, ErrSyntax
		}
		v, err := p.group()
		if err != nil {
			return nil, err
		}
		switch name {
		case "abs":
			return new(big.Rat).Abs(v), nil
		case "avrunda":
			v, _ = new(big.Rat).SetString(v.FloatString(0))
			return v, nil
		}
		return apply(f, v)
	}
	return nil, ErrSyntax
}

func (p *parser) group() (*big.Rat, error) {
	p.take("(")
	v, _, err := p.sum()
	if err == nil && !p.take(")") {
		err = ErrSyntax
	}
	return v, err
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// number läser ett tal med komma eller punkt. Mellanslag får stå mellan
// tusental: 1 250 000.
func (p *parser) number() (*big.Rat, error) {
	var b strings.Builder
	point := false
	for p.at < len(p.in) {
		r := p.in[p.at]
		switch {
		case isDigit(r):
			b.WriteRune(r)
		case (r == ',' || r == '.') && !point:
			point = true
			b.WriteByte('.')
		case r == ' ' && !point && p.thousands():
		default:
			r = 0
		}
		if r == 0 {
			break
		}
		p.at++
	}
	text := b.String()
	if text == "." || strings.HasSuffix(text, ".") {
		return nil, ErrSyntax
	}
	if strings.HasPrefix(text, ".") {
		text = "0" + text
	}
	v, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil, ErrSyntax
	}
	return checked(v)
}

// thousands säger om det efter mellanslaget står exakt tre siffror.
func (p *parser) thousands() bool {
	n := 0
	for i := p.at + 1; i < len(p.in) && isDigit(p.in[i]); i++ {
		n++
	}
	return n == 3
}

func apply(f func(float64) float64, v *big.Rat) (*big.Rat, error) {
	x, _ := v.Float64()
	return fromFloat(f(x))
}

// fromFloat avrundar till femton siffror, så att sin(30) blir 0,5.
func fromFloat(x float64) (*big.Rat, error) {
	switch {
	case math.IsNaN(x):
		return nil, ErrDomain
	case math.IsInf(x, 1):
		return nil, ErrBig
	case math.IsInf(x, -1):
		return nil, ErrDomain // log(0)
	case math.Abs(x) < 1e-15:
		return new(big.Rat), nil
	}
	v, ok := new(big.Rat).SetString(strconv.FormatFloat(x, 'g', 15, 64))
	if !ok {
		return nil, ErrDomain
	}
	return v, nil
}

func format(v *big.Rat) string {
	if v.IsInt() {
		if s := v.Num().String(); len(s) <= wholeDigits {
			return "= " + s
		}
	}
	s := new(big.Float).SetPrec(maxBits).SetRat(v).Text('g', digits)
	sign := "≈ "
	if shown, ok := new(big.Rat).SetString(s); ok && shown.Cmp(v) == 0 {
		sign = "= "
	}
	mantissa, exponent, scientific := strings.Cut(s, "e")
	s = strings.Replace(mantissa, ".", ",", 1)
	if scientific {
		n, _ := strconv.Atoi(exponent)
		s += "·10^" + strconv.Itoa(n)
	}
	return sign + s
}
