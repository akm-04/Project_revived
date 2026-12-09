package otabuild

import (
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
)

// testCorpusSource adapts the embedded battle corpus to the build's narrow
// port. The production composition supplies the same bytes from
// cmd/gxb-operator.
type testCorpusSource struct {
	corpus *combatcorpus.Corpus
}

var _ CorpusSource = testCorpusSource{}

func buildCorpus(t *testing.T) CorpusSource {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return testCorpusSource{corpus: corpus}
}

func (source testCorpusSource) ID() string { return source.corpus.ID() }

func (source testCorpusSource) SourceArchiveSHA256() string {
	return source.corpus.SourceArchiveSHA256()
}

func (source testCorpusSource) ModuleSources() map[string]string {
	manifest := source.corpus.Manifest()
	modules := make(map[string]string, len(manifest.Modules))
	for _, record := range manifest.Modules {
		modules[record.Name] = record.SourcePath
	}
	return modules
}

func (source testCorpusSource) Module(name string) (string, bool) { return source.corpus.Module(name) }

func (source testCorpusSource) TableNames() []string {
	manifest := source.corpus.Manifest()
	names := make([]string, 0, len(manifest.Tables))
	for _, record := range manifest.Tables {
		names = append(names, record.Name)
	}
	return names
}

func (source testCorpusSource) TablePayload(name string) ([]byte, error) {
	return source.corpus.TablePayload(name)
}
