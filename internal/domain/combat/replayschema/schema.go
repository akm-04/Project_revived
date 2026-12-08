// Package replayschema validates canonical combat replay report bytes against
// REPLAY_REPORT_SCHEMA_V1 (CLIENT_BATTLE_ROUTE_V3 ruling 14).
//
// The accepted schema travels with the package, so the validator is driven by
// the same document the Python reference checker reads and no field, limit or
// pattern lives only in Go code. Validation never re-encodes the bytes it
// accepts. The package is pure: no filesystem, database, network or clock
// access.
package replayschema

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
)

//go:embed testdata/replay_report_schema_v1.json
var embeddedSchema []byte

// The spec's type vocabulary is defined by REPLAY_REPORT_SCHEMA_V1.md
// sections 4, 9 and 12 and implemented identically by testdata/check_schema.py.
const (
	defaultStringMaxLength      = 4096
	defaultCollectionMaxEntries = 1000000000
	fighterIndexMaxLength       = 8
	fighterIndexPatternText     = `^[AB]\|[1-9][0-9]{0,3}$`
	frameKeyPatternText         = `^[0-9]{1,6}$`
	recordsMaxDepth             = 8
	recordsMaxKeyLength         = 64
	recordsMaxStringLength      = 1024
	recordsKeyPatternText       = `^[A-Za-z0-9_|:.\-]{1,64}$`
)

var (
	fighterIndexPattern = regexp.MustCompile(fighterIndexPatternText)
	frameKeyPattern     = regexp.MustCompile(frameKeyPatternText)
	recordsKeyPattern   = regexp.MustCompile(recordsKeyPatternText)
)

type budgetLimits struct {
	MaxBytes int `json:"max_bytes"`
	MaxDepth int `json:"max_depth"`
	MaxNodes int `json:"max_nodes"`
}

type schemaDocument struct {
	Budgets       budgetLimits       `json:"budgets"`
	Root          rawNode            `json:"root"`
	Definitions   map[string]rawNode `json:"definitions"`
	ExtensionKeys []string           `json:"extension_keys"`
}

// rawNode mirrors one node of the declarative schema format documented in
// REPLAY_REPORT_SCHEMA_V1.md section 12.
type rawNode struct {
	Ref      string             `json:"ref"`
	Type     string             `json:"type"`
	Closed   bool               `json:"closed"`
	Fields   map[string]rawNode `json:"fields"`
	Required []string           `json:"required"`
	Optional []string           `json:"optional"`
	Key      *rawNode           `json:"key"`
	Value    json.RawMessage    `json:"value"`
	Items    json.RawMessage    `json:"items"`
	Variants []rawNode          `json:"variants"`
	Min      *float64           `json:"min"`
	Max      *float64           `json:"max"`
	MinItems *float64           `json:"min_items"`
	MaxItems *float64           `json:"max_items"`
	Enum     []int64            `json:"enum"`
	MaxLen   *int               `json:"max_len"`
	Pattern  string             `json:"pattern"`
}

type nodeKind uint8

const (
	kindInteger nodeKind = iota
	kindNumber
	kindBoolean
	kindString
	kindConstant
	kindObject
	kindMap
	kindFrameMap
	kindArray
	kindArrayOrEmptyObject
	kindOneOf
	kindRecords
	kindFighterIndex
)

type node struct {
	kind nodeKind

	refName string
	ref     *node

	constantValue string

	minNumber    float64
	maxNumber    float64
	hasMinNumber bool
	hasMaxNumber bool

	minInteger    int64
	maxInteger    int64
	hasMinInteger bool
	hasMaxInteger bool
	enum          []int64

	maxLength int
	pattern   *regexp.Regexp

	fields   map[string]*node
	required []string
	optional []string
	closed   bool

	key      *node
	value    *node
	items    *node
	tuple    []*node
	variants []*node

	minCount int
	maxCount int
}

type schema struct {
	budgets       budgetLimits
	root          *node
	definitions   map[string]*node
	extensionKeys []string
}

var acceptedSchema = loadSchema()

// NodeBudget is REPLAY_REPORT_SCHEMA_V1's node budget, so a wire decoder walks
// a report under the same limit the validator enforces.
func NodeBudget() int { return acceptedSchema.budgets.MaxNodes }

type schemaBuilder struct {
	definitions map[string]*node
}

func loadSchema() *schema {
	var document schemaDocument
	if err := json.Unmarshal(embeddedSchema, &document); err != nil {
		panic("replayschema: embedded schema is not valid JSON: " + err.Error())
	}
	if document.Budgets.MaxBytes <= 0 || document.Budgets.MaxDepth <= 0 || document.Budgets.MaxNodes <= 0 {
		panic("replayschema: embedded schema has an empty budget")
	}
	builder := &schemaBuilder{definitions: make(map[string]*node, len(document.Definitions))}
	for name, raw := range document.Definitions {
		builder.definitions[name] = builder.buildNode(raw)
	}
	root := builder.buildNode(document.Root)
	builder.resolve(root)
	for _, definition := range builder.definitions {
		builder.resolve(definition)
	}
	return &schema{
		budgets:       document.Budgets,
		root:          root,
		definitions:   builder.definitions,
		extensionKeys: document.ExtensionKeys,
	}
}

func (b *schemaBuilder) buildNode(raw rawNode) *node {
	if raw.Ref != "" {
		return &node{refName: raw.Ref}
	}
	switch raw.Type {
	case "int":
		built := &node{kind: kindInteger, enum: raw.Enum}
		built.hasMinInteger, built.minInteger = integerBound(raw.Min)
		built.hasMaxInteger, built.maxInteger = integerBound(raw.Max)
		return built
	case "number":
		built := &node{kind: kindNumber, hasMinNumber: raw.Min != nil, hasMaxNumber: raw.Max != nil}
		if raw.Min != nil {
			built.minNumber = *raw.Min
		}
		if raw.Max != nil {
			built.maxNumber = *raw.Max
		}
		return built
	case "bool":
		return &node{kind: kindBoolean}
	case "string":
		return &node{kind: kindString, maxLength: raw.maxLenOrDefault(), pattern: compilePattern(raw.Pattern)}
	case "const":
		var constant string
		if err := json.Unmarshal(raw.Value, &constant); err != nil {
			panic(fmt.Sprintf("replayschema: const node has a non-string value: %v", err))
		}
		return &node{kind: kindConstant, constantValue: constant}
	case "object":
		built := &node{kind: kindObject, required: raw.Required, optional: raw.Optional, closed: raw.Closed, fields: make(map[string]*node, len(raw.Fields))}
		for name, field := range raw.Fields {
			built.fields[name] = b.buildNode(field)
		}
		for _, name := range append(append([]string{}, raw.Required...), raw.Optional...) {
			if _, known := built.fields[name]; !known {
				panic(fmt.Sprintf("replayschema: object field %q is listed but not defined", name))
			}
		}
		return built
	case "map":
		if raw.Key == nil || len(raw.Value) == 0 {
			panic("replayschema: map node needs key and value")
		}
		return &node{
			kind:     kindMap,
			key:      b.buildNode(*raw.Key),
			value:    b.buildNode(mustNode(raw.Value)),
			minCount: countBound(raw.Min, 0),
			maxCount: countBound(raw.Max, defaultCollectionMaxEntries),
		}
	case "frame_map":
		if len(raw.Value) == 0 {
			panic("replayschema: frame_map node needs a value")
		}
		return &node{kind: kindFrameMap, value: b.buildNode(mustNode(raw.Value))}
	case "array":
		built := &node{
			kind:     kindArray,
			minCount: countBound(raw.MinItems, 0),
			maxCount: countBound(raw.MaxItems, defaultCollectionMaxEntries),
		}
		built.tuple, built.items = itemsOf(b, raw.Items)
		return built
	case "array_or_empty_object":
		built := &node{
			kind:     kindArrayOrEmptyObject,
			minCount: countBound(raw.MinItems, 0),
			maxCount: countBound(raw.MaxItems, defaultCollectionMaxEntries),
		}
		built.tuple, built.items = itemsOf(b, raw.Items)
		return built
	case "one_of":
		if len(raw.Variants) == 0 {
			panic("replayschema: one_of node has no variants")
		}
		built := &node{kind: kindOneOf, variants: make([]*node, 0, len(raw.Variants))}
		for _, variant := range raw.Variants {
			built.variants = append(built.variants, b.buildNode(variant))
		}
		return built
	case "records":
		return &node{kind: kindRecords}
	case "fighter_index":
		return &node{kind: kindFighterIndex, maxLength: fighterIndexMaxLength, pattern: fighterIndexPattern}
	default:
		panic(fmt.Sprintf("replayschema: unknown schema node type %q", raw.Type))
	}
}

func (b *schemaBuilder) resolve(current *node) {
	if current.refName != "" {
		target, known := b.definitions[current.refName]
		if !known {
			panic(fmt.Sprintf("replayschema: unknown schema definition %q", current.refName))
		}
		current.ref = target
		return
	}
	for _, field := range current.fields {
		b.resolve(field)
	}
	if current.key != nil {
		b.resolve(current.key)
	}
	if current.value != nil {
		b.resolve(current.value)
	}
	if current.items != nil {
		b.resolve(current.items)
	}
	for _, item := range current.tuple {
		b.resolve(item)
	}
	for _, variant := range current.variants {
		b.resolve(variant)
	}
}

func (raw rawNode) maxLenOrDefault() int {
	if raw.MaxLen != nil {
		return *raw.MaxLen
	}
	return defaultStringMaxLength
}

func integerBound(bound *float64) (bool, int64) {
	if bound == nil {
		return false, 0
	}
	if *bound != math.Trunc(*bound) || *bound < math.MinInt64 || *bound > math.MaxInt64 {
		panic(fmt.Sprintf("replayschema: integer bound %v is not an int64", *bound))
	}
	return true, int64(*bound)
}

func countBound(bound *float64, fallback int) int {
	if bound == nil {
		return fallback
	}
	if *bound != math.Trunc(*bound) || *bound < 0 || *bound > math.MaxInt32 {
		panic(fmt.Sprintf("replayschema: collection bound %v is not a count", *bound))
	}
	return int(*bound)
}

func compilePattern(text string) *regexp.Regexp {
	if text == "" {
		return nil
	}
	compiled, err := regexp.Compile(text)
	if err != nil {
		panic(fmt.Sprintf("replayschema: schema pattern %q does not compile: %v", text, err))
	}
	return compiled
}

func mustNode(raw json.RawMessage) rawNode {
	var parsed rawNode
	if err := json.Unmarshal(raw, &parsed); err != nil {
		panic(fmt.Sprintf("replayschema: schema node is not valid JSON: %v", err))
	}
	return parsed
}

func itemsOf(builder *schemaBuilder, raw json.RawMessage) ([]*node, *node) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		panic("replayschema: array node has no items")
	}
	if trimmed[0] != '[' {
		return nil, builder.buildNode(mustNode(trimmed))
	}
	var raws []rawNode
	if err := json.Unmarshal(trimmed, &raws); err != nil {
		panic(fmt.Sprintf("replayschema: array tuple is not valid JSON: %v", err))
	}
	tuple := make([]*node, 0, len(raws))
	for _, item := range raws {
		tuple = append(tuple, builder.buildNode(item))
	}
	return tuple, nil
}
