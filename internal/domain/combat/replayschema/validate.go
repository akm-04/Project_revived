package replayschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Rule names the schema clause a rejection belongs to.
type Rule string

const (
	RuleBudget          Rule = "budget"
	RuleEncoding        Rule = "encoding"
	RuleSyntax          Rule = "syntax"
	RuleDuplicateMember Rule = "duplicate_member"
	RuleNonFiniteNumber Rule = "non_finite_number"
	RuleDepth           Rule = "depth"
	RuleNodes           Rule = "nodes"
	RuleNull            Rule = "null"
	RuleType            Rule = "type"
	RuleMissingField    Rule = "missing_field"
	RuleUnknownField    Rule = "unknown_field"
	RuleBound           Rule = "bound"
	RuleLength          Rule = "length"
	RulePattern         Rule = "pattern"
	RuleConstant        Rule = "constant"
	RuleVariant         Rule = "variant"
	RuleRecords         Rule = "records"
	RuleSemantic        Rule = "semantic"
)

// Error is the typed rejection Validate returns. Path is the JSON path of the
// offending value (for example "$.fighter.A|1.hero.partner_id") and Rule names
// the schema clause that rejected it.
type Error struct {
	Path   string
	Rule   Rule
	Detail string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s (rule %s)", e.Path, e.Detail, e.Rule)
}

var utf8ByteOrderMark = []byte{0xEF, 0xBB, 0xBF}

// Validate checks raw canonical replay report bytes against
// REPLAY_REPORT_SCHEMA_V1 in the order section 16 fixes: the byte budget
// before any parse, then UTF-8, duplicate members and non-finite numbers
// while decoding, then node and depth budgets, then the closed shapes, then
// the cross-field semantic rules.
func Validate(report []byte) error {
	limits := acceptedSchema.budgets
	if len(report) > limits.MaxBytes {
		return newError(RuleBudget, "$", "%d bytes exceeds the %d byte budget", len(report), limits.MaxBytes)
	}
	if bytes.HasPrefix(report, utf8ByteOrderMark) {
		return newError(RuleEncoding, "$", "UTF-8 BOM is not canonical")
	}
	if !utf8.Valid(report) {
		return newError(RuleEncoding, "$", "body is not valid UTF-8")
	}
	root, failure := decodeReport(report, limits)
	if failure != nil {
		return failure
	}
	if failure := checkValue(root, acceptedSchema.root, &pathBuffer{}); failure != nil {
		return failure
	}
	if failure := checkSemantics(root); failure != nil {
		return failure
	}
	return nil
}

func newError(rule Rule, path string, format string, arguments ...any) *Error {
	return &Error{Path: path, Rule: rule, Detail: fmt.Sprintf(format, arguments...)}
}

type valueKind uint8

const (
	kindNullValue valueKind = iota
	kindBooleanValue
	kindNumberValue
	kindStringValue
	kindArrayValue
	kindObjectValue
)

type value struct {
	kind     valueKind
	boolean  bool
	number   json.Number
	text     string
	elements []*value
	members  []member
	index    map[string]int
}

type member struct {
	name  string
	value *value
}

func (current *value) field(name string) (*value, bool) {
	if current.kind != kindObjectValue {
		return nil, false
	}
	position, known := current.index[name]
	if !known {
		return nil, false
	}
	return current.members[position].value, true
}

func (current *value) integerValue() (int64, bool) {
	if current.kind != kindNumberValue {
		return 0, false
	}
	parsed, err := strconv.ParseInt(current.number.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

func (current *value) stringValue() string {
	if current.kind != kindStringValue {
		return ""
	}
	return current.text
}

type pathSegment struct {
	field   string
	index   int
	isIndex bool
}

type pathBuffer struct {
	segments []pathSegment
}

func (buffer *pathBuffer) pushField(name string) {
	buffer.segments = append(buffer.segments, pathSegment{field: name})
}

func (buffer *pathBuffer) pushIndex(index int) {
	buffer.segments = append(buffer.segments, pathSegment{index: index, isIndex: true})
}

func (buffer *pathBuffer) pop() {
	buffer.segments = buffer.segments[:len(buffer.segments)-1]
}

func (buffer *pathBuffer) String() string {
	var builder strings.Builder
	builder.WriteByte('$')
	for _, segment := range buffer.segments {
		if segment.isIndex {
			builder.WriteByte('[')
			builder.WriteString(strconv.Itoa(segment.index))
			builder.WriteByte(']')
			continue
		}
		builder.WriteByte('.')
		builder.WriteString(segment.field)
	}
	return builder.String()
}

type reportDecoder struct {
	tokens *json.Decoder
	limits budgetLimits
	nodes  int
	path   pathBuffer
}

func decodeReport(report []byte, limits budgetLimits) (*value, *Error) {
	tokens := json.NewDecoder(bytes.NewReader(report))
	tokens.UseNumber()
	decoder := &reportDecoder{tokens: tokens, limits: limits}
	root, failure := decoder.decodeValue(1)
	if failure != nil {
		return nil, failure
	}
	token, err := tokens.Token()
	if err == nil {
		return nil, newError(RuleSyntax, "$", "trailing data after the report: %v", token)
	}
	if err != io.EOF {
		return nil, newError(RuleSyntax, "$", "not JSON: %v", err)
	}
	return root, nil
}

func (decoder *reportDecoder) decodeValue(level int) (*value, *Error) {
	token, err := decoder.tokens.Token()
	if err != nil {
		if err == io.EOF {
			if decoder.nodes == 0 {
				return nil, newError(RuleSyntax, "$", "empty body")
			}
			return nil, newError(RuleSyntax, decoder.path.String(), "unexpected end of input")
		}
		return nil, newError(RuleSyntax, decoder.path.String(), "not JSON: %v", err)
	}
	if level > decoder.limits.MaxDepth {
		return nil, newError(RuleDepth, decoder.path.String(), "depth %d exceeds %d", level, decoder.limits.MaxDepth)
	}
	decoder.nodes++
	if decoder.nodes > decoder.limits.MaxNodes {
		return nil, newError(RuleNodes, decoder.path.String(), "%d nodes exceed %d", decoder.nodes, decoder.limits.MaxNodes)
	}

	switch parsed := token.(type) {
	case json.Delim:
		switch parsed {
		case '{':
			return decoder.decodeObject(level)
		case '[':
			return decoder.decodeArray(level)
		default:
			return nil, newError(RuleSyntax, decoder.path.String(), "unexpected delimiter %q", parsed)
		}
	case string:
		return &value{kind: kindStringValue, text: parsed}, nil
	case json.Number:
		if nonFiniteLiteral(parsed.String()) {
			return nil, newError(RuleNonFiniteNumber, decoder.path.String(), "%s is not a finite number", parsed)
		}
		return &value{kind: kindNumberValue, number: parsed}, nil
	case bool:
		return &value{kind: kindBooleanValue, boolean: parsed}, nil
	case nil:
		return &value{kind: kindNullValue}, nil
	default:
		return nil, newError(RuleSyntax, decoder.path.String(), "unsupported JSON token %T", token)
	}
}

func (decoder *reportDecoder) decodeObject(level int) (*value, *Error) {
	object := &value{kind: kindObjectValue, index: make(map[string]int)}
	for decoder.tokens.More() {
		token, err := decoder.tokens.Token()
		if err != nil {
			return nil, decoder.syntaxFailure(err)
		}
		name, isName := token.(string)
		if !isName {
			return nil, newError(RuleSyntax, decoder.path.String(), "object member name expected")
		}
		if _, duplicate := object.index[name]; duplicate {
			return nil, newError(RuleDuplicateMember, decoder.path.String(), "duplicate object member %q", name)
		}
		object.index[name] = len(object.members)
		decoder.path.pushField(name)
		child, failure := decoder.decodeValue(level + 1)
		decoder.path.pop()
		if failure != nil {
			return nil, failure
		}
		object.members = append(object.members, member{name: name, value: child})
	}
	closing, err := decoder.tokens.Token()
	if err != nil {
		return nil, decoder.syntaxFailure(err)
	}
	if closing != json.Delim('}') {
		return nil, newError(RuleSyntax, decoder.path.String(), "object is not closed")
	}
	return object, nil
}

func (decoder *reportDecoder) decodeArray(level int) (*value, *Error) {
	array := &value{kind: kindArrayValue}
	for decoder.tokens.More() {
		decoder.path.pushIndex(len(array.elements))
		child, failure := decoder.decodeValue(level + 1)
		decoder.path.pop()
		if failure != nil {
			return nil, failure
		}
		array.elements = append(array.elements, child)
	}
	closing, err := decoder.tokens.Token()
	if err != nil {
		return nil, decoder.syntaxFailure(err)
	}
	if closing != json.Delim(']') {
		return nil, newError(RuleSyntax, decoder.path.String(), "array is not closed")
	}
	return array, nil
}

func (decoder *reportDecoder) syntaxFailure(err error) *Error {
	if err == io.EOF {
		return newError(RuleSyntax, decoder.path.String(), "unexpected end of input")
	}
	return newError(RuleSyntax, decoder.path.String(), "not JSON: %v", err)
}

func nonFiniteLiteral(literal string) bool {
	if !strings.ContainsAny(literal, ".eE") {
		return false
	}
	parsed, err := strconv.ParseFloat(literal, 64)
	if err != nil {
		return true
	}
	return math.IsInf(parsed, 0) || math.IsNaN(parsed)
}
