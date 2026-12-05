// Package operatorcatalog is the compiled-content source of the operator item
// catalogue: it reads the embedded generated resource catalogue and the
// generated client item presentation rows and hands the application its plain
// document.
package operatorcatalog

import (
	"errors"
	"time"

	appcatalog "gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/content/builtin"
)

// Load builds the catalogue from the content this binary was compiled with.
func Load(generatedAt time.Time) (appcatalog.Document, error) {
	catalog, err := builtin.Load()
	if err != nil {
		return appcatalog.Document{}, err
	}
	resources := make([]appcatalog.Resource, 0, len(catalog.Resources.Resources))
	for _, definition := range catalog.Resources.Resources {
		resources = append(resources, appcatalog.Resource{
			DefinitionKey: definition.DefinitionKey,
			Class:         definition.Class,
			Activation:    definition.SettlementActivation,
			ItemID:        definition.ItemID,
			ItemType:      definition.ItemType,
			StackCap:      definition.StackCap,
			ResourceKey:   definition.ResourceKey,
			Reason:        definition.Reason,
		})
	}
	items := make([]appcatalog.ItemPresentation, 0, len(catalog.ItemPresentation.Items))
	presentations := make(map[int64]appcatalog.ItemPresentation, len(catalog.ItemPresentation.Items))
	for _, item := range catalog.ItemPresentation.Items {
		presentation := appcatalog.ItemPresentation{ID: item.ID, Name: item.Name, Icon: item.Icon, Quality: item.Quality, SubType: item.SubType}
		items = append(items, presentation)
		presentations[item.ID] = presentation
	}
	skinHeroNames := make(map[int64]string, len(catalog.Appearance.QualifiedSkinAcquisitionItems))
	skinCards := make(map[int64]int64, len(catalog.Appearance.QualifiedSkinAcquisitionItems))
	for _, skin := range catalog.Appearance.QualifiedSkinAcquisitionItems {
		skinCards[skin.ItemID] = skin.ModelID
		girl, found := presentations[skin.HeroOriginTableID]
		if !found {
			continue
		}
		skinHeroNames[skin.ItemID] = girl.Name
	}
	for index := range items {
		items[index].SkinHeroName = skinHeroNames[items[index].ID]
		items[index].SkinCardID = skinCards[items[index].ID]
	}
	if len(items) == 0 {
		return appcatalog.Document{}, errors.New("operator catalogue: compiled client item rows are missing")
	}
	return appcatalog.Build(resources, items, generatedAt)
}

// LoadHeroNames maps every normal hero's table id to its client name. The
// operator item catalogue omits PARTNER_ENTITY rows, so the run builder proves
// a hero goods slot against this map.
func LoadHeroNames() (map[int64]string, error) {
	catalog, err := builtin.Load()
	if err != nil {
		return nil, err
	}
	presentations := make(map[int64]string, len(catalog.ItemPresentation.Items))
	for _, item := range catalog.ItemPresentation.Items {
		presentations[item.ID] = item.Name
	}
	names := make(map[int64]string, len(catalog.HeroCore.Templates))
	for _, template := range catalog.HeroCore.Templates {
		if template.TableID <= 0 || template.TableID != template.OriginTableID {
			continue
		}
		if name, found := presentations[template.TableID]; found {
			names[template.TableID] = name
		}
	}
	return names, nil
}
