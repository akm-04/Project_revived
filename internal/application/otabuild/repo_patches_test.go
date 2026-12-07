package otabuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOptInRepositoryPatchesApplyToStock applies every client/ota patch to the
// decompiled stock tree, so a stale anchor or pin fails here instead of in ota build.
func TestOptInRepositoryPatchesApplyToStock(t *testing.T) {
	stockRoot := os.Getenv("GXB_STOCK_SOURCE")
	if stockRoot == "" {
		t.Skip("GXB_STOCK_SOURCE not set")
	}
	patchesRoot := filepath.Join("..", "..", "..", "client", "ota", "patches")
	if _, err := collectPatches(patchesRoot, stockSource{root: stockRoot}, map[string][]byte{}); err != nil {
		t.Fatalf("repository patches: %v", err)
	}

	_, patched, err := applyPatchDirectory(filepath.Join(patchesRoot, "awake_aegis_mission_type"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("awake_aegis_mission_type: %v", err)
	}
	stageOne := awakenMissionRow(t, string(patched), "1105001")
	stageTwo := awakenMissionRow(t, string(patched), "1105002")
	if !strings.Contains(stageOne, "\"Exclusive Gear:\"") || strings.Contains(stageOne, "Chapter %s") {
		t.Fatalf("1105001 (stage 1 is printed verbatim) must read Exclusive Gear:\n%s", stageOne)
	}
	if !strings.Contains(stageTwo, "\"Chapter %s\"") || strings.Contains(stageTwo, "Exclusive Gear:") {
		t.Fatalf("1105002 (stage 2 formats the chapter) must read Chapter %%s:\n%s", stageTwo)
	}

	_, himiko, err := applyPatchDirectory(filepath.Join(patchesRoot, "awake_himiko_preview_link"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("awake_himiko_preview_link: %v", err)
	}
	finalStage := strings.Split(awakenMissionRow(t, string(himiko), "1197003"), "\n")
	if len(finalStage) < 9 || strings.TrimSpace(finalStage[8]) != "\"1197001\"," {
		t.Fatalf("1197003 must link back to the active stage 1197001, not the cancelled 1197002:\n%s", strings.Join(finalStage, "\n"))
	}

	_, awakeSkinRefresh, err := applyPatchDirectory(filepath.Join(patchesRoot, "awake_claim_skin_refresh"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("awake_claim_skin_refresh: %v", err)
	}
	patchedAwake := string(awakeSkinRefresh)
	if !strings.Contains(patchedAwake, "\n\t\t\t\tvar_39_2:setTableID(var_0_6:afterAwakenID(var_37_1))\n") {
		t.Fatalf("awake_claim_skin_refresh dropped the stock table update")
	}
	if !strings.Contains(patchedAwake, "\n\t\t\t\tif var_39_2.illusionSkinId_ ~= nil and var_39_2.illusionSkinId_ <= 1 then\n\t\t\t\t\tvar_39_2.illusionSkinId_ = 1\n\t\t\t\tend\n") {
		t.Fatalf("awake_claim_skin_refresh must select the awakening card in the claim callback")
	}
	if strings.Count(patchedAwake, "var_39_2.illusionSkinId_ = 1") != 1 {
		t.Fatalf("awake_claim_skin_refresh must select the awakening card exactly once")
	}

	_, tujian, err := applyPatchDirectory(filepath.Join(patchesRoot, "tujian_skin_index_bounds"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("tujian_skin_index_bounds: %v", err)
	}
	patchedTujian := string(tujian)
	if strings.Contains(patchedTujian, "return arg_68_0.hero.illusionSkinId_ + 1") {
		t.Fatalf("tujian_skin_index_bounds kept the unbounded illusion index")
	}
	if !strings.Contains(patchedTujian, "if var_68_1 < 1 or var_68_1 > #arg_68_1 then") {
		t.Fatalf("tujian_skin_index_bounds must bound the skin index to the cards the hero has")
	}

	_, activityNormal, err := applyPatchDirectory(filepath.Join(patchesRoot, "activity_normal_missing_title"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("activity_normal_missing_title: %v", err)
	}
	if !strings.Contains(string(activityNormal), "if var_3_6 then") {
		t.Fatalf("activity_normal_missing_title must guard the title sprite")
	}

	// T0050: the §7 forest shop row 30 and the gift that backs its preview.
	_, shop, err := applyPatchDirectory(filepath.Join(patchesRoot, "zhuge_shop_row30_item"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("zhuge_shop_row30_item: %v", err)
	}
	shopRow := patchedTableRow(t, string(shop), "30")
	for _, want := range []string{"\"90009206\"", "\"3\"", "\"-1\"", "\"Dot of Bamboo Stick x10\""} {
		if !strings.Contains(shopRow, want) {
			t.Fatalf("zhuge_shop_row30_item row 30 missing %s:\n%s", want, shopRow)
		}
	}
	if got := strings.Count(shopRow, "\""); got != 28 {
		t.Fatalf("zhuge_shop_row30_item row 30 has %d quoted values, want 14", got/2)
	}
	_, gift, err := applyPatchDirectory(filepath.Join(patchesRoot, "zhuge_shop_row30_gift"), stockSource{root: stockRoot}, map[string][]byte{})
	if err != nil {
		t.Fatalf("zhuge_shop_row30_gift: %v", err)
	}
	giftRow := patchedTableRow(t, string(gift), "90009206")
	for _, want := range []string{"\"60001129\"", "\"10\""} {
		if !strings.Contains(giftRow, want) {
			t.Fatalf("zhuge_shop_row30_gift gift 90009206 missing %s:\n%s", want, giftRow)
		}
	}
	if got := strings.Count(giftRow, "\""); got != 50 {
		t.Fatalf("zhuge_shop_row30_gift gift 90009206 has %d quoted values, want 25", got/2)
	}

	// T0076: MID 231 awards carry a summon_coin entry (table_id -1) that must
	// not reach Backpack:addItemsByID, and the guard chains with the two other
	// SelfPlayer patches in directory-name order.
	selfPlayer := map[string][]byte{}
	var patchedSelfPlayer []byte
	for _, name := range []string{"gachapon_currency_award_guard", "selfplayer_prefetch", "x01_voice_on_demand"} {
		target, content, err := applyPatchDirectory(filepath.Join(patchesRoot, name), stockSource{root: stockRoot}, selfPlayer)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		selfPlayer[target] = content
		patchedSelfPlayer = content
	}
	if !strings.Contains(string(patchedSelfPlayer), "\n\t\tif tonumber(iter_229_3.table_id) > 0 then\n\t\t\targ_229_0:getBackpack():addItemsByID(tonumber(iter_229_3.table_id), tonumber(iter_229_3.item_num))\n\t\tend\n") {
		t.Fatalf("gachapon_currency_award_guard must guard the non-item award")
	}
	if strings.Count(string(patchedSelfPlayer), "addItemsByID(tonumber(iter_229_3.table_id)") != 1 {
		t.Fatalf("gachapon_currency_award_guard must keep exactly one backpack call")
	}
	if !strings.Contains(string(patchedSelfPlayer), "arg_9_0:getAbtestGroupByKey") {
		t.Fatalf("selfplayer_prefetch overlay missing from the composed output")
	}
	if !strings.Contains(string(patchedSelfPlayer), "GXB_LEGACY_VOICE_ROOT") {
		t.Fatalf("x01_voice_on_demand overlay missing from the composed output")
	}
}

// patchedTableRow returns one generated Lua table row as its source text.
func patchedTableRow(t *testing.T, table, id string) string {
	t.Helper()
	start := strings.Index(table, "\n\t\t{\n\t\t\t\""+id+"\",")
	if start < 0 {
		t.Fatalf("row %s not found", id)
	}
	start++
	end := strings.Index(table[start:], "\n\t\t}")
	return table[start : start+end]
}

func awakenMissionRow(t *testing.T, table, id string) string {
	t.Helper()
	start := strings.Index(table, "{\n\t\t\t\""+id+"\",")
	if start < 0 {
		t.Fatalf("row %s not found", id)
	}
	end := strings.Index(table[start:], "\n\t\t}")
	return table[start : start+end]
}
