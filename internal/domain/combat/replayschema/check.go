package replayschema

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

func checkValue(current *value, spec *node, path *pathBuffer) *Error {
	if spec.ref != nil {
		return checkValue(current, spec.ref, path)
	}
	if current.kind == kindNullValue {
		return newError(RuleNull, path.String(), "null is never canonical")
	}
	switch spec.kind {
	case kindInteger:
		return checkInteger(current, spec, path)
	case kindNumber:
		return checkNumber(current, spec, path)
	case kindBoolean:
		if current.kind != kindBooleanValue {
			return typeError(path, "boolean", current)
		}
		return nil
	case kindString:
		return checkString(current, spec, path)
	case kindConstant:
		if current.kind != kindStringValue || current.text != spec.constantValue {
			return newError(RuleConstant, path.String(), "expected constant %q", spec.constantValue)
		}
		return nil
	case kindObject:
		return checkObject(current, spec, path)
	case kindMap:
		return checkMap(current, spec, path)
	case kindFrameMap:
		return checkFrameMap(current, spec, path)
	case kindArray:
		return checkArray(current, spec, path)
	case kindArrayOrEmptyObject:
		return checkArrayOrEmptyObject(current, spec, path)
	case kindOneOf:
		return checkOneOf(current, spec, path)
	case kindRecords:
		return checkRecords(current, path, 1)
	case kindFighterIndex:
		return checkString(current, spec, path)
	default:
		panic("replayschema: unknown compiled node kind")
	}
}

func checkInteger(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindNumberValue {
		return typeError(path, "integer", current)
	}
	literal := current.number.String()
	if strings.ContainsAny(literal, ".eE") {
		return typeError(path, "integer", current)
	}
	parsed, err := strconv.ParseInt(literal, 10, 64)
	if err != nil {
		return newError(RuleBound, path.String(), "%s is outside the accepted integer range", literal)
	}
	if len(spec.enum) > 0 && !containsInteger(spec.enum, parsed) {
		return newError(RuleBound, path.String(), "%d is not one of %v", parsed, spec.enum)
	}
	if spec.hasMinInteger && parsed < spec.minInteger {
		return integerBoundError(path, parsed, spec)
	}
	if spec.hasMaxInteger && parsed > spec.maxInteger {
		return integerBoundError(path, parsed, spec)
	}
	return nil
}

func integerBoundError(path *pathBuffer, parsed int64, spec *node) *Error {
	if spec.hasMinInteger && spec.hasMaxInteger {
		return newError(RuleBound, path.String(), "%d is outside [%d, %d]", parsed, spec.minInteger, spec.maxInteger)
	}
	if spec.hasMinInteger {
		return newError(RuleBound, path.String(), "%d is below %d", parsed, spec.minInteger)
	}
	return newError(RuleBound, path.String(), "%d is above %d", parsed, spec.maxInteger)
}

func containsInteger(values []int64, wanted int64) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func checkNumber(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindNumberValue {
		return typeError(path, "number", current)
	}
	literal := current.number.String()
	parsed, err := strconv.ParseFloat(literal, 64)
	if err != nil {
		if spec.hasMinNumber || spec.hasMaxNumber {
			return newError(RuleBound, path.String(), "%s is outside the accepted number range", literal)
		}
		return newError(RuleNonFiniteNumber, path.String(), "%s is not a finite number", literal)
	}
	if math.IsInf(parsed, 0) || math.IsNaN(parsed) {
		return newError(RuleNonFiniteNumber, path.String(), "%s is not a finite number", literal)
	}
	if spec.hasMinNumber && parsed < spec.minNumber {
		return newError(RuleBound, path.String(), "%s is below %v", literal, spec.minNumber)
	}
	if spec.hasMaxNumber && parsed > spec.maxNumber {
		return newError(RuleBound, path.String(), "%s is above %v", literal, spec.maxNumber)
	}
	return nil
}

func checkString(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindStringValue {
		return typeError(path, "string", current)
	}
	if utf8.RuneCountInString(current.text) > spec.maxLength {
		return newError(RuleLength, path.String(), "string longer than %d", spec.maxLength)
	}
	if spec.pattern != nil && !spec.pattern.MatchString(current.text) {
		return newError(RulePattern, path.String(), "string %q does not match %s", current.text, spec.pattern.String())
	}
	return nil
}

func checkObject(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindObjectValue {
		return typeError(path, "object", current)
	}
	for _, name := range spec.required {
		if _, present := current.field(name); !present {
			return newError(RuleMissingField, path.String(), "missing required field %q", name)
		}
	}
	if spec.closed {
		for _, currentMember := range current.members {
			if _, known := spec.fields[currentMember.name]; !known {
				return newError(RuleUnknownField, path.String(), "unknown field %q", currentMember.name)
			}
		}
	}
	for _, currentMember := range current.members {
		fieldSpec, known := spec.fields[currentMember.name]
		if !known {
			continue
		}
		path.pushField(currentMember.name)
		failure := checkValue(currentMember.value, fieldSpec, path)
		path.pop()
		if failure != nil {
			return failure
		}
	}
	return nil
}

func checkMap(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindObjectValue {
		return typeError(path, "object map", current)
	}
	if len(current.members) < spec.minCount || len(current.members) > spec.maxCount {
		return newError(RuleBound, path.String(), "%d entries are outside [%d, %d]", len(current.members), spec.minCount, spec.maxCount)
	}
	for _, currentMember := range current.members {
		if failure := checkMapKey(currentMember.name, spec.key, path); failure != nil {
			return failure
		}
		path.pushField(currentMember.name)
		failure := checkValue(currentMember.value, spec.value, path)
		path.pop()
		if failure != nil {
			return failure
		}
	}
	return nil
}

func checkMapKey(name string, spec *node, path *pathBuffer) *Error {
	if spec.ref != nil {
		return checkMapKey(name, spec.ref, path)
	}
	switch spec.kind {
	case kindString, kindFighterIndex:
		if utf8.RuneCountInString(name) > spec.maxLength {
			return newError(RuleLength, mapKeyPath(path, name), "string longer than %d", spec.maxLength)
		}
		if spec.pattern != nil && !spec.pattern.MatchString(name) {
			return newError(RulePattern, mapKeyPath(path, name), "string %q does not match %s", name, spec.pattern.String())
		}
		return nil
	default:
		keyValue := &value{kind: kindStringValue, text: name}
		path.pushField(name)
		failure := checkValue(keyValue, spec, path)
		path.pop()
		return failure
	}
}

func mapKeyPath(path *pathBuffer, name string) string {
	return fmt.Sprintf("%s key %q", path.String(), name)
}

func checkFrameMap(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindObjectValue {
		return typeError(path, "frame map", current)
	}
	for _, currentMember := range current.members {
		if !frameKeyPattern.MatchString(currentMember.name) {
			return newError(RulePattern, path.String(), "frame key %q must be 1 to 6 decimal digits", currentMember.name)
		}
		path.pushField(currentMember.name)
		failure := checkValue(currentMember.value, spec.value, path)
		path.pop()
		if failure != nil {
			return failure
		}
	}
	return nil
}

func checkArray(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind != kindArrayValue {
		return typeError(path, "array", current)
	}
	if len(current.elements) < spec.minCount || len(current.elements) > spec.maxCount {
		return newError(RuleBound, path.String(), "%d items are outside [%d, %d]", len(current.elements), spec.minCount, spec.maxCount)
	}
	if len(spec.tuple) > 0 {
		if len(current.elements) != len(spec.tuple) {
			return newError(RuleLength, path.String(), "tuple length %d, want %d", len(current.elements), len(spec.tuple))
		}
		for position, itemSpec := range spec.tuple {
			path.pushIndex(position)
			failure := checkValue(current.elements[position], itemSpec, path)
			path.pop()
			if failure != nil {
				return failure
			}
		}
		return nil
	}
	for position, element := range current.elements {
		path.pushIndex(position)
		failure := checkValue(element, spec.items, path)
		path.pop()
		if failure != nil {
			return failure
		}
	}
	return nil
}

func checkArrayOrEmptyObject(current *value, spec *node, path *pathBuffer) *Error {
	if current.kind == kindObjectValue {
		if len(current.members) != 0 {
			return newError(RuleType, path.String(), "object where the writer emits an array")
		}
		return nil
	}
	return checkArray(current, spec, path)
}

func checkOneOf(current *value, spec *node, path *pathBuffer) *Error {
	failures := make([]string, 0, len(spec.variants))
	for _, variant := range spec.variants {
		failure := checkValue(current, variant, path)
		if failure == nil {
			return nil
		}
		failures = append(failures, failure.Error())
	}
	return newError(RuleVariant, path.String(), "matches no variant (%s)", strings.Join(failures, "; "))
}

func checkRecords(current *value, path *pathBuffer, level int) *Error {
	if level > recordsMaxDepth {
		return newError(RuleRecords, path.String(), "records value nested deeper than %d", recordsMaxDepth)
	}
	switch current.kind {
	case kindBooleanValue, kindNumberValue:
		return nil
	case kindStringValue:
		if utf8.RuneCountInString(current.text) > recordsMaxStringLength {
			return newError(RuleRecords, path.String(), "records string longer than %d", recordsMaxStringLength)
		}
		return nil
	case kindArrayValue:
		for position, element := range current.elements {
			path.pushIndex(position)
			failure := checkRecords(element, path, level+1)
			path.pop()
			if failure != nil {
				return failure
			}
		}
		return nil
	case kindObjectValue:
		for _, currentMember := range current.members {
			if len(currentMember.name) > recordsMaxKeyLength || !recordsKeyPattern.MatchString(currentMember.name) {
				return newError(RuleRecords, path.String(), "records key %q is not accepted", currentMember.name)
			}
			path.pushField(currentMember.name)
			failure := checkRecords(currentMember.value, path, level+1)
			path.pop()
			if failure != nil {
				return failure
			}
		}
		return nil
	default:
		return newError(RuleRecords, path.String(), "unsupported records value")
	}
}

func typeError(path *pathBuffer, expected string, current *value) *Error {
	return newError(RuleType, path.String(), "expected %s, got %s", expected, describeValueKind(current.kind))
}

func describeValueKind(kind valueKind) string {
	switch kind {
	case kindNullValue:
		return "null"
	case kindBooleanValue:
		return "boolean"
	case kindNumberValue:
		return "number"
	case kindStringValue:
		return "string"
	case kindArrayValue:
		return "array"
	case kindObjectValue:
		return "object"
	default:
		return "unknown"
	}
}
