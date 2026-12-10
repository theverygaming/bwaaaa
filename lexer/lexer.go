package lexer

import "strconv"
import "unicode"
import "unicode/utf8"
import "errors"
import "io"
import "log"
import "bwaaaa/bwaaaa/ast"
import "sort"

type TokenType int

const (
	TokenError TokenType = iota
	TokenEOF
	// operators
	TokenPlus
	TokenMinus
	TokenMul
	TokenDiv
	TokenPct
	TokenEquals
	TokenEqualsEquals
	TokenExclamation
	TokenExclamationEquals
	TokenAndAnd
	TokenPipePipe
	TokenQuestion
	TokenDot
	TokenTripleDot
	TokenComma
	TokenLt
	TokenLtEq
	TokenGt
	TokenGtEq
	// symbols
	TokenAt
	TokenSemicolon
	TokenColon
	TokenLeftParen
	TokenRightParen
	TokenLeftBrace
	TokenRightBrace
	TokenLeftBracket
	TokenRightBracket
	// basic types
	TokenInt
	TokenFloat
	TokenString
	// Keywords/Identifiers
	TokenIdentifier
	TokenKwTrue
	TokenKwFalse
	TokenKwNull
	TokenKwIf
	TokenKwThen
	TokenKwElse
	TokenKwInherit
	TokenKwWith
	TokenKwRec
	TokenKwLet
	TokenKwIn
)

type Token struct {
	ast.LocationInfo
	Type TokenType
	Value any
}

func (i Token) AsString() string {
	if s, ok := i.Value.(string); ok {
		return s
	}
	return ""
}

func (i Token) AsInt() int64 {
	if s, ok := i.Value.(int64); ok {
		return s
	}
	return 0
}

func (i Token) AsFloat() float64 {
	if s, ok := i.Value.(float64); ok {
		return s
	}
	return 0.0
}

func (i Token) AsError() error {
	if s, ok := i.Value.(error); ok {
		return s
	}
	return errors.New("???")
}

func (i Token) String() string {
	switch i.Type {
	case TokenError:
		return "lexer error: " + i.AsError().Error()
	case TokenEOF:
		return "EOF!"
	case TokenPlus:
		return "+"
	case TokenMinus:
		return "-"
	case TokenMul:
		return "*"
	case TokenDiv:
		return "/"
	case TokenPct:
		return "%"
	case TokenEquals:
		return "="
	case TokenEqualsEquals:
		return "=="
	case TokenExclamation:
		return "!"
	case TokenExclamationEquals:
		return "!="
	case TokenAndAnd:
		return "&&"
	case TokenPipePipe:
		return "||"
	case TokenQuestion:
		return "?"
	case TokenDot:
		return "."
	case TokenComma:
		return ","
	case TokenLt:
		return "<"
	case TokenLtEq:
		return "<="
	case TokenGt:
		return ">"
	case TokenGtEq:
		return ">="
	case TokenAt:
		return "@"
	case TokenSemicolon:
		return ";"
	case TokenColon:
		return ":"
	case TokenLeftParen:
		return "("
	case TokenRightParen:
		return ")"
	case TokenLeftBrace:
		return "{"
	case TokenRightBrace:
		return "}"
	case TokenLeftBracket:
		return "["
	case TokenRightBracket:
		return "]"
	case TokenInt:
		return strconv.FormatInt(i.AsInt(), 10)
	case TokenFloat:
		return strconv.FormatFloat(i.AsFloat(), 'f', -1, 64)
	case TokenString:
		return "\"" + i.AsString() + "\""
	case TokenIdentifier:
		return i.AsString()
	case TokenKwTrue:
		return "true"
	case TokenKwFalse:
		return "false"
	case TokenKwNull:
		return "null"
	case TokenKwIf:
		return "if"
	case TokenKwThen:
		return "then"
	case TokenKwElse:
		return "else"
	case TokenKwInherit:
		return "inherit"
	case TokenKwWith:
		return "with"
	case TokenKwRec:
		return "rec"
	case TokenKwLet:
		return "let"
	case TokenKwIn:
		return "in"
	default:
		return "???"
	}
}

type Lexer struct {
	input string
	inputFilePath string // input file path if it exists. Otherwise ""
	inputNewlines []int // list of indicies into input where a newline occours
	pos int // offset in string
	width int // width of current rune
	futureToken Token // next token
}

func New(
	input string, // actual input
	inputFilePath string, // input file path if it exists. Otherwise ""
) *Lexer {
	inputNewlines := []int{0}
	for i, c := range input {
		if c == '\n' {
			inputNewlines = append(inputNewlines, i)
		}
	}
	lex := Lexer{
		input: input,
		inputFilePath: inputFilePath,
		inputNewlines: inputNewlines,
		pos: 0,
		width: 0,
	}
	lex.Next() // to initialize futureToken so the first Peek or Next will return something
	return &lex
}

func (lex *Lexer) Peek() Token {
	return lex.futureToken
}

func (lex *Lexer) Next() Token {
	current := lex.futureToken
	lex.futureToken = lex.nextToken()
	return current
}

func (lex *Lexer) loc(pos int) ast.LocationInfo {
	line := sort.Search(len(lex.inputNewlines), func (i int) bool {
		return lex.inputNewlines[i] > pos
	})
	return ast.LocationInfo{
		File: lex.inputFilePath,
		Line: line,
		Col: (pos - lex.inputNewlines[line - 1]) + 1,
	}
}

func (lex *Lexer) mTkp(pos int, t TokenType, v any) Token {
	return Token{LocationInfo: lex.loc(pos), Type: t, Value: v}
}

func (lex *Lexer) mTk(t TokenType, v any) Token {
	return lex.mTkp(lex.pos - lex.width, t, v)
}

func (lex *Lexer) nextToken() Token {
	err := lex.skipCommentsAndWhitespace()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return lex.mTk(TokenEOF, nil)
		}
		return lex.mTk(TokenError, err)
	}
	r, err := lex.next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return lex.mTk(TokenEOF, nil)
		}
		return lex.mTk(TokenError, err)
	}

	// single character stuff
	switch r {
	case '+':
		return lex.mTk(TokenPlus, nil)
	case '-':
		return lex.mTk(TokenMinus, nil)
	case '*':
		return lex.mTk(TokenMul, nil)
	case '/':
		return lex.mTk(TokenDiv, nil)
	case '%':
		return lex.mTk(TokenPct, nil)
	case '?':
		return lex.mTk(TokenQuestion, nil)
	case ',':
		return lex.mTk(TokenComma, nil)
	case '@':
		return lex.mTk(TokenAt, nil)
	case ';':
		return lex.mTk(TokenSemicolon, nil)
	case ':':
		return lex.mTk(TokenColon, nil)
	case '(':
		return lex.mTk(TokenLeftParen, nil)
	case ')':
		return lex.mTk(TokenRightParen, nil)
	case '{':
		return lex.mTk(TokenLeftBrace, nil)
	case '}':
		return lex.mTk(TokenRightBrace, nil)
	case '[':
		return lex.mTk(TokenLeftBracket, nil)
	case ']':
		return lex.mTk(TokenRightBracket, nil)
	}
	lex.back()

	// FIXME: this is cursed. The error handling is a damn mess everywhere :c
	// =, ==, !, !=, ., ..., <= and >=
	start := lex.pos
	r1, err := lex.next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return lex.mTkp(start, TokenEOF, nil)
		}
		return lex.mTkp(start, TokenError, err)
	}
	startr2 := lex.pos
	r2, err2 := lex.next()
	r3, err3 := lex.next()
	if r1 == '=' {
		if err2 == nil && r2 == '=' {
			return lex.mTkp(start, TokenEqualsEquals, nil)
		}
		lex.pos = startr2
		return lex.mTkp(start, TokenEquals, nil)
	}
	if r1 == '!' {
		if err2 == nil && r2 == '=' {
			return lex.mTkp(start, TokenExclamationEquals, nil)
		}
		lex.pos = startr2
		return lex.mTkp(start, TokenExclamation, nil)
	}
	if r1 == '.' {
		if err2 == nil && r2 == '.' && err3 == nil && r3 == '.' {
			return lex.mTkp(start, TokenTripleDot, nil)
		}
		lex.pos = startr2
		return lex.mTkp(start, TokenDot, nil)
	}
	if r1 == '<' {
		if err2 == nil && r2 == '=' {
			return lex.mTkp(start, TokenLtEq, nil)
		}
		lex.pos = startr2
		return lex.mTkp(start, TokenLt, nil)
	}
	if r1 == '>' {
		if err2 == nil && r2 == '=' {
			return lex.mTkp(start, TokenGtEq, nil)
		}
		lex.pos = startr2
		return lex.mTkp(start, TokenGt, nil)
	}
	if r1 == '&' && err2 == nil && r2 == '&' {
		return lex.mTkp(start, TokenAndAnd, nil)
	}
	if r1 == '|' && err2 == nil && r2 == '|' {
		return lex.mTkp(start, TokenPipePipe, nil)
	}
	lex.pos = start

	// prefix stuff
	switch r {
	case '"':
		return lex.scanString()
	}

	if unicode.IsDigit(r) {
		return lex.scanNumber()
	} else if isIdentifierRune(r) {
		return lex.scanIdentifier()
	}

	return lex.mTk(TokenError, errors.New("unexpected token: " + string(r)))
}

func (lex *Lexer) scanNumber() Token {
	start := lex.pos
	isFloat := false
	isHex := false
	gotEOF := false
	for {
		r, err := lex.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				// on EOF the number just ends here and we go with it!
				gotEOF = true
				break
			}
			return lex.mTkp(start, TokenError, err)
		}
		// float
		if r == '.' {
			// extra dot or hex? Impossible.
			if isFloat {
				return lex.mTkp(start, TokenError, errors.New("more than one dot float"))
			}
			if isHex {
				return lex.mTkp(start, TokenError, errors.New("hex & float number???"))
			}
			isFloat = true
			continue
		}
		// hex
		if r == 'x' {
			// needs to start with 0x for hex
			if !(lex.pos - start == 2 && lex.input[start] == '0') {
				return lex.mTkp(start, TokenError, errors.New("invalid hex number"))
			}
			isHex = true
			continue
		}
		if !(unicode.IsDigit(r) || (isHex && ((r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')))) {
			break
		}
	}
	if !gotEOF {
		lex.back()
	}
	n := lex.pos - start
	if isFloat {
		val, err := strconv.ParseFloat(lex.input[start:start+n], 64)
		if err != nil {
			return lex.mTkp(start, TokenError, err)
		}
		return lex.mTkp(start, TokenFloat, val)
	} else {
		base := 10
		offset := 0
		if isHex {
			base = 16
			offset = 2
		}
		val, err := strconv.ParseInt(lex.input[start+offset:start+n], base, 64)
		if err != nil {
			return lex.mTkp(start, TokenError, err)
		}
		return lex.mTkp(start, TokenInt, val)
	}
}

func (lex *Lexer) scanIdentifier() Token {
	start := lex.pos
	gotEOF := false
	for {
		r, err := lex.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				// on EOF the indentifier just ends here and we go with it!
				gotEOF = true
				break
			}
			return lex.mTkp(start, TokenError, err)
		}

		if !isIdentifierRune(r) {
			break
		}
	}
	if !gotEOF {
		lex.back()
	}
	n := lex.pos - start
	ident := lex.input[start:start+n]

	switch ident {
	case "true":
		return lex.mTkp(start, TokenKwTrue, nil)
	case "false":
		return lex.mTkp(start, TokenKwFalse, nil)
	case "null":
		return lex.mTkp(start, TokenKwNull, nil)
	case "if":
		return lex.mTkp(start, TokenKwIf, nil)
	case "then":
		return lex.mTkp(start, TokenKwThen, nil)
	case "else":
		return lex.mTkp(start, TokenKwElse, nil)
	case "inherit":
		return lex.mTkp(start, TokenKwInherit, nil)
	case "with":
		return lex.mTkp(start, TokenKwWith, nil)
	case "rec":
		return lex.mTkp(start, TokenKwRec, nil)
	case "let":
		return lex.mTkp(start, TokenKwLet, nil)
	case "in":
		return lex.mTkp(start, TokenKwIn, nil)
	}

	return lex.mTkp(start, TokenIdentifier, ident)
}

func (lex *Lexer) scanString() Token {
	quotechar := '"'
	start := lex.pos
	result := ""
	escaped := false
	loop:
	for {
		r, err := lex.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return lex.mTkp(start, TokenEOF, nil)
			}
			return lex.mTkp(start, TokenError, err)
		}

		if escaped {
			switch r {
			case '\\':
				result += string('\\')
			case 'n':
				result += string('\n')
			case quotechar:
				result += string(quotechar)
			default:
				result += string(r)
				log.Println("unknown escape sequence \\" + string(r) + " - taking the char after the backslash as is")
			}
			escaped = false
			continue
		}

		switch r {
		case '\\':
			escaped = true
			continue
		case quotechar:
			// start quote
			if lex.pos - start == 1 {
				continue
			}
			// end quote
			break loop
		}

		// normal char
		result += string(r)
	}

	return Token{Type: TokenString, Value: result}
}

func (lex *Lexer) skipCommentsAndWhitespace() error {
	for {
		err := lex.skipWhitespace()
		if err != nil {
			return err
		}
		r, err := lex.next()
		if err != nil {
			return err
		}
		if r == '#' {
			err := lex.skipLine()
			if err != nil {
				return err
			}
			continue
		}
		break
	}
	lex.back()
	return nil
}

func (lex *Lexer) skipWhitespace() error {
	for {
		r, err := lex.next()
		if err != nil {
			return err
		}
		if !unicode.IsSpace(r) {
			break
		}
	}
	lex.back()
	return nil
}

func (lex *Lexer) skipLine() error {
	for {
		r, err := lex.next()
		if err != nil {
			return err
		}
		if r == '\n' {
			break
		}
	}
	return nil
}

func (lex *Lexer) next() (rune, error) {
	if lex.pos >= len(lex.input) {
		return 0, io.EOF
	}
	val, width := utf8.DecodeRuneInString(lex.input[lex.pos:])
	lex.pos += width
	lex.width = width
	return val, nil
}

func (lex *Lexer) back() {
	lex.pos -= lex.width
}

func isIdentifierRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '\''
}
