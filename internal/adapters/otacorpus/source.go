// Package otacorpus supplies the OTA code lane with the pinned battle corpus
// bytes the server resolver runs, through otabuild's narrow read port
// (CLIENT_BATTLE_ROUTE_V3 ruling 8).
package otacorpus

import (
	"gxb.local/backend/v2/internal/application/otabuild"
	"gxb.local/backend/v2/internal/content/combatcorpus"
)

// Source adapts the embedded combat corpus to otabuild.CorpusSource.
type Source struct {
	Corpus *combatcorpus.Corpus
}

var _ otabuild.CorpusSource = Source{}

func (source Source) ID() string { return source.Corpus.ID() }

func (source Source) SourceArchiveSHA256() string { return source.Corpus.SourceArchiveSHA256() }

func (source Source) ModuleSources() map[string]string {
	manifest := source.Corpus.Manifest()
	modules := make(map[string]string, len(manifest.Modules))
	for _, record := range manifest.Modules {
		modules[record.Name] = record.SourcePath
	}
	return modules
}

func (source Source) Module(name string) (string, bool) { return source.Corpus.Module(name) }

func (source Source) TableNames() []string {
	manifest := source.Corpus.Manifest()
	names := make([]string, 0, len(manifest.Tables))
	for _, record := range manifest.Tables {
		names = append(names, record.Name)
	}
	return names
}

func (source Source) TablePayload(name string) ([]byte, error) {
	return source.Corpus.TablePayload(name)
}
