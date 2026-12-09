package skinrun

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The client tables are Lua table files in the stock decompiled format: a BOM,
// "return {", the keys array and the rows array. The builder writes and reads
// exactly that format so the compiled file can be compared with the catalogue.
const (
	luaBOM    = "\uFEFF"
	luaCRLF   = "\r\n"
	luaIndent = "\t"
)

var errLuaTable = errors.New("skinrun: the Lua table is not the expected string-table shape")

type luaValue struct {
	text   string
	isText bool
	table  *luaTable
}

type luaTable struct {
	keys   []string
	fields map[string]*luaValue
	items  []*luaValue
}

type luaToken struct {
	kind string // "{", "}", ",", "=", "text", "name"
	text string
}

func lexLua(text string) ([]luaToken, error) {
	tokens := make([]luaToken, 0, 256)
	for index := 0; index < len(text); {
		character := text[index]
		switch {
		case character == ' ' || character == '\t' || character == '\r' || character == '\n':
			index++
		case character == '-' && index+1 < len(text) && text[index+1] == '-':
			for index < len(text) && text[index] != '\n' {
				index++
			}
		case character == '{' || character == '}' || character == ',' || character == '=':
			tokens = append(tokens, luaToken{kind: string(character)})
			index++
		case character == '"':
			value, next, err := readLuaString(text, index)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, luaToken{kind: "text", text: value})
			index = next
		case isLuaNameStart(character):
			start := index
			for index < len(text) && isLuaNamePart(text[index]) {
				index++
			}
			tokens = append(tokens, luaToken{kind: "name", text: text[start:index]})
		default:
			return nil, fmt.Errorf("%w: unexpected character %q", errLuaTable, character)
		}
	}
	return tokens, nil
}

func isLuaNameStart(character byte) bool {
	return character == '_' || (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
}

func isLuaNamePart(character byte) bool {
	return isLuaNameStart(character) || (character >= '0' && character <= '9')
}

func readLuaString(text string, start int) (string, int, error) {
	var builder strings.Builder
	for index := start + 1; index < len(text); index++ {
		character := text[index]
		if character == '"' {
			return builder.String(), index + 1, nil
		}
		if character != '\\' {
			builder.WriteByte(character)
			continue
		}
		index++
		if index >= len(text) {
			break
		}
		switch text[index] {
		case 'n':
			builder.WriteByte('\n')
		case 't':
			builder.WriteByte('\t')
		default:
			builder.WriteByte(text[index])
		}
	}
	return "", 0, fmt.Errorf("%w: unterminated string", errLuaTable)
}

type luaParser struct {
	tokens []luaToken
	index  int
}

func (parser *luaParser) peek() (luaToken, bool) {
	if parser.index >= len(parser.tokens) {
		return luaToken{}, false
	}
	return parser.tokens[parser.index], true
}

func (parser *luaParser) next() (luaToken, error) {
	token, found := parser.peek()
	if !found {
		return luaToken{}, fmt.Errorf("%w: unexpected end", errLuaTable)
	}
	parser.index++
	return token, nil
}

func (parser *luaParser) expect(kind string) error {
	token, err := parser.next()
	if err != nil {
		return err
	}
	if token.kind != kind {
		return fmt.Errorf("%w: want %q, got %q", errLuaTable, kind, token.kind)
	}
	return nil
}

func parseLuaValue(parser *luaParser) (*luaValue, error) {
	token, err := parser.next()
	if err != nil {
		return nil, err
	}
	switch token.kind {
	case "text":
		return &luaValue{text: token.text, isText: true}, nil
	case "{":
		return parseLuaTableBody(parser)
	default:
		return nil, fmt.Errorf("%w: value starts with %q", errLuaTable, token.kind)
	}
}

func parseLuaTableBody(parser *luaParser) (*luaValue, error) {
	table := &luaTable{fields: map[string]*luaValue{}}
	for {
		token, found := parser.peek()
		if !found {
			return nil, fmt.Errorf("%w: unexpected end", errLuaTable)
		}
		if token.kind == "}" {
			parser.index++
			return &luaValue{table: table}, nil
		}
		if token.kind == "name" {
			if _, keyed := table.fields[token.text]; keyed {
				return nil, fmt.Errorf("%w: duplicate key %q", errLuaTable, token.text)
			}
			parser.index++
			if err := parser.expect("="); err != nil {
				return nil, err
			}
			value, err := parseLuaValue(parser)
			if err != nil {
				return nil, err
			}
			table.fields[token.text] = value
			table.keys = append(table.keys, token.text)
		} else {
			value, err := parseLuaValue(parser)
			if err != nil {
				return nil, err
			}
			table.items = append(table.items, value)
		}
		token, found = parser.peek()
		if !found {
			return nil, fmt.Errorf("%w: unexpected end", errLuaTable)
		}
		if token.kind == "," {
			parser.index++
			continue
		}
		if token.kind != "}" {
			return nil, fmt.Errorf("%w: after a table entry came %q", errLuaTable, token.kind)
		}
	}
}

// parseLuaTable parses "return { ... }" and returns the top table.
func parseLuaTable(content []byte) (*luaTable, error) {
	text := strings.TrimPrefix(string(content), luaBOM)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	tokens, err := lexLua(text)
	if err != nil {
		return nil, err
	}
	parser := &luaParser{tokens: tokens}
	token, err := parser.next()
	if err != nil {
		return nil, err
	}
	if token.kind != "name" || token.text != "return" {
		return nil, fmt.Errorf("%w: the file does not return a table", errLuaTable)
	}
	value, err := parseLuaValue(parser)
	if err != nil {
		return nil, err
	}
	if _, trailing := parser.peek(); trailing {
		return nil, fmt.Errorf("%w: trailing tokens", errLuaTable)
	}
	return value.table, nil
}

func (table *luaTable) stringField(name string) (string, bool) {
	value, found := table.fields[name]
	if !found || value.table != nil {
		return "", false
	}
	return value.text, true
}

func (table *luaTable) stringItems() ([]string, error) {
	out := make([]string, 0, len(table.items))
	for _, item := range table.items {
		if item.table != nil {
			return nil, errLuaTable
		}
		out = append(out, item.text)
	}
	return out, nil
}

// ClientTable is the parsed activity_skin_consume_set table.
type ClientTable struct {
	Keys []string
	Rows [][]string
}

// ParseClientTable parses the emitted client table back into strings.
func ParseClientTable(content []byte) (ClientTable, error) {
	top, err := parseLuaTable(content)
	if err != nil {
		return ClientTable{}, err
	}
	keysValue, found := top.fields["keys"]
	if !found || keysValue.table == nil {
		return ClientTable{}, fmt.Errorf("%w: no keys array", errLuaTable)
	}
	keys, err := keysValue.table.stringItems()
	if err != nil {
		return ClientTable{}, err
	}
	rowsValue, found := top.fields["rows"]
	if !found || rowsValue.table == nil {
		return ClientTable{}, fmt.Errorf("%w: no rows array", errLuaTable)
	}
	rows := make([][]string, 0, len(rowsValue.table.items))
	for _, item := range rowsValue.table.items {
		if item.table == nil {
			return ClientTable{}, errLuaTable
		}
		row, err := item.table.stringItems()
		if err != nil {
			return ClientTable{}, err
		}
		rows = append(rows, row)
	}
	return ClientTable{Keys: keys, Rows: rows}, nil
}

// catalogueTableRow is one parsed activity_skin_consume_set row.
type catalogueTableRow struct {
	ID       int64
	Name     string
	Consume  int64
	Exclude  []int64
	GiftID   int64
	VIPLimit int64
}

func catalogueRowsFromTable(table ClientTable) ([]catalogueTableRow, error) {
	column := make(map[string]int, len(table.Keys))
	for index, key := range table.Keys {
		column[key] = index
	}
	needed := []string{"id", "name", "consume", "exclude", "gift", "vip_limit"}
	for _, key := range needed {
		if _, found := column[key]; !found {
			return nil, fmt.Errorf("%w: the table has no %s column", errLuaTable, key)
		}
	}
	rows := make([]catalogueTableRow, 0, len(table.Rows))
	for _, values := range table.Rows {
		if len(values) != len(table.Keys) {
			return nil, fmt.Errorf("%w: a row has %d cells for %d keys", errLuaTable, len(values), len(table.Keys))
		}
		id, err := parseInt(values[column["id"]])
		if err != nil {
			return nil, err
		}
		consume, err := parseInt(values[column["consume"]])
		if err != nil {
			return nil, err
		}
		gift, err := parseInt(values[column["gift"]])
		if err != nil {
			return nil, err
		}
		vip, err := parseInt(values[column["vip_limit"]])
		if err != nil {
			return nil, err
		}
		exclude, err := parseExclude(values[column["exclude"]])
		if err != nil {
			return nil, err
		}
		rows = append(rows, catalogueTableRow{ID: id, Name: values[column["name"]], Consume: consume, Exclude: exclude, GiftID: gift, VIPLimit: vip})
	}
	return rows, nil
}

func parseInt(text string) (int64, error) {
	value, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not an integer", errLuaTable, text)
	}
	return value, nil
}

func parseExclude(text string) ([]int64, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	parts := strings.Split(text, "|")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		value, err := parseInt(part)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

// renderClientTable writes the whole activity_skin_consume_set.lua in the
// stock file's exact format (BOM, CRLF, tab indentation, quoted strings).
func renderClientTable(template Template, rows []Row) []byte {
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{
			strconv.FormatInt(row.ID, 10),
			row.Name,
			strconv.FormatInt(row.Consume, 10),
			formatExclude(template.Exclude[row.ID]),
			strconv.FormatInt(template.GiftIDs[row.ID], 10),
			strconv.FormatInt(row.VIPLimit, 10),
		})
	}
	return renderStringTable(template.TableKeys, tableRows)
}

// renderMarketClientTable writes the whole activity_market_item.lua in the
// same stock format.
func renderMarketClientTable(template Template, rows []MarketRow) []byte {
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{
			strconv.FormatInt(row.ID, 10),
			strconv.FormatInt(row.ItemID, 10),
			row.Name,
			strconv.FormatInt(row.Num, 10),
			strconv.FormatInt(row.Price, 10),
			strconv.FormatInt(row.PersonalLimit, 10),
			strconv.FormatInt(row.AllserverLimit, 10),
		})
	}
	return renderStringTable(template.TableKeys, tableRows)
}

// renderStringTable writes a keys array and string rows in the stock format.
func renderStringTable(keys []string, rows [][]string) []byte {
	var builder strings.Builder
	builder.WriteString(luaBOM)
	builder.WriteString("return {")
	builder.WriteString(luaCRLF)
	builder.WriteString(luaIndent + "keys = {")
	builder.WriteString(luaCRLF)
	for index, key := range keys {
		builder.WriteString(luaIndent + luaIndent + quoteLua(key))
		if index != len(keys)-1 {
			builder.WriteString(",")
		}
		builder.WriteString(luaCRLF)
	}
	builder.WriteString(luaIndent + "},")
	builder.WriteString(luaCRLF)
	builder.WriteString(luaIndent + "rows = {")
	builder.WriteString(luaCRLF)
	for rowIndex, cells := range rows {
		builder.WriteString(luaIndent + luaIndent + "{")
		builder.WriteString(luaCRLF)
		for cellIndex, cell := range cells {
			builder.WriteString(luaIndent + luaIndent + luaIndent + quoteLua(cell))
			if cellIndex != len(cells)-1 {
				builder.WriteString(",")
			}
			builder.WriteString(luaCRLF)
		}
		builder.WriteString(luaIndent + luaIndent + "}")
		if rowIndex != len(rows)-1 {
			builder.WriteString(",")
		}
		builder.WriteString(luaCRLF)
	}
	builder.WriteString(luaIndent + "}")
	builder.WriteString(luaCRLF)
	builder.WriteString("}")
	builder.WriteString(luaCRLF)
	return []byte(builder.String())
}

func quoteLua(text string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\r", "\\r", "\t", "\\t")
	return "\"" + replacer.Replace(text) + "\""
}

func formatExclude(exclude []int64) string {
	parts := make([]string, 0, len(exclude))
	for _, id := range exclude {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, "|")
}

// renderGiftRow writes one gift.lua row block in the stock layout (LF; the
// stock patch pipeline normalizes newlines before it compares).
func renderGiftRow(template Template, giftID int64, description string, items []GiftItem) []byte {
	itemIDs := make([]string, 0, len(items))
	itemNums := make([]string, 0, len(items))
	for _, item := range items {
		itemIDs = append(itemIDs, strconv.FormatInt(item.ItemID, 10))
		itemNums = append(itemNums, strconv.FormatInt(item.Num, 10))
	}
	values := map[string]string{
		"id":               strconv.FormatInt(giftID, 10),
		"desc":             description,
		"items":            strings.Join(itemIDs, "|"),
		"item_nums":        strings.Join(itemNums, "|"),
		"drops":            "0",
		"crystal":          "0",
		"mana":             "0",
		"energy":           "0",
		"vip_exp":          "0",
		"arena_coin":       "0",
		"march_coin":       "0",
		"lucky_coin":       "0",
		"friendship_coin":  "0",
		"skin_fragment":    "0",
		"summon_id":        "",
		"summon_init_time": "",
		"equip":            "0",
		"exp":              "0",
		"badge":            "0",
		"soul":             "0",
		"vip":              "0",
		"ex_badge":         "",
		"tutor_coin":       "",
		"skin_coin":        "0",
		"spirit_energy":    "",
	}
	var builder strings.Builder
	builder.WriteString("\t\t{\n")
	for index, key := range template.GiftKeys {
		builder.WriteString("\t\t\t" + quoteLua(values[key]))
		if index != len(template.GiftKeys)-1 {
			builder.WriteString(",")
		}
		builder.WriteString("\n")
	}
	builder.WriteString("\t\t}")
	return []byte(builder.String())
}

// parseGiftRow reads one emitted gift row block back into its items.
func parseGiftRow(template Template, content []byte) (int64, string, []GiftItem, error) {
	tokens, err := lexLua("return {" + string(content) + "}")
	if err != nil {
		return 0, "", nil, err
	}
	parser := &luaParser{tokens: tokens}
	if _, err := parser.next(); err != nil {
		return 0, "", nil, err
	}
	value, err := parseLuaValue(parser)
	if err != nil {
		return 0, "", nil, err
	}
	if len(value.table.items) != 1 || value.table.items[0].table == nil {
		return 0, "", nil, errLuaTable
	}
	values, err := value.table.items[0].table.stringItems()
	if err != nil {
		return 0, "", nil, err
	}
	if len(values) != len(template.GiftKeys) {
		return 0, "", nil, fmt.Errorf("%w: a gift row has %d cells for %d keys", errLuaTable, len(values), len(template.GiftKeys))
	}
	column := make(map[string]int, len(template.GiftKeys))
	for index, key := range template.GiftKeys {
		column[key] = index
	}
	giftID, err := parseInt(values[column["id"]])
	if err != nil {
		return 0, "", nil, err
	}
	items, err := parseGiftItems(values[column["items"]], values[column["item_nums"]])
	if err != nil {
		return 0, "", nil, err
	}
	return giftID, values[column["desc"]], items, nil
}

func parseGiftItems(idsText, numsText string) ([]GiftItem, error) {
	if strings.TrimSpace(idsText) == "" && strings.TrimSpace(numsText) == "" {
		return nil, nil
	}
	idParts := strings.Split(idsText, "|")
	numParts := strings.Split(numsText, "|")
	if len(idParts) != len(numParts) {
		return nil, fmt.Errorf("%w: gift items and nums differ in length", errLuaTable)
	}
	items := make([]GiftItem, 0, len(idParts))
	for index := range idParts {
		itemID, err := parseInt(idParts[index])
		if err != nil {
			return nil, err
		}
		num, err := parseInt(numParts[index])
		if err != nil {
			return nil, err
		}
		items = append(items, GiftItem{ItemID: itemID, Num: num})
	}
	return items, nil
}

// renderTranslationRow writes one translation.lua row block.
func renderTranslationRow(key, value string) []byte {
	return []byte("\t\t{\n\t\t\t" + quoteLua(key) + ",\n\t\t\t" + quoteLua(value) + "\n\t\t}")
}
