package main

import (
	"context"
	"log/slog"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
)

// secretsOut is who a version saved for a document still in the old form is by, and rewriteNote says why.
var secretsOut = domain.ServicePerson("secrets-out")

const rewriteNote = "Rewritten without its secret fields. Key values are set in Connections or on the Keys tab of a repository, and no value changed."

// settleStored seeds the settings when none are stored, then saves the stored documents still in the old form in the
// new form.
func settleStored(ctx context.Context, cfg config, db *store.Store, svc *settings.Service, box settings.Sealer) error {
	if err := seedSettings(ctx, svc, cfg.seedSettingsFile); err != nil {
		return err
	}
	saveNewForms(ctx, svc, newRepoSpecs(cfg, db, svc, box), db)
	return nil
}

// saveNewForms saves the newest settings and each repository's newest spec once more in the new form when it still
// holds a secret field, as the editor already shows it. Older versions stay as they are. Of replicas starting together
// the store's base check lets one save each, and a later start finds nothing to do. A failure is logged, and the next
// start tries again: the portal still reads the old form.
func saveNewForms(ctx context.Context, svc *settings.Service, specs *repospec.Service, db *store.Store) {
	if v, err := svc.SaveNewForm(ctx, secretsOut, rewriteNote); err != nil {
		slog.Warn("settings not saved in the new form", "err", err)
	} else if v.N > 0 {
		slog.Info("settings saved in the new form", "version", v.N)
	}
	repos, err := db.RepoSpecRepos(ctx)
	if err != nil {
		slog.Warn("repo specs not saved in the new form", "err", err)
		return
	}
	for _, repo := range repos {
		if v, err := specs.SaveNewForm(ctx, domain.RepoSettings(repo), secretsOut, rewriteNote); err != nil {
			slog.Warn("repo spec not saved in the new form", "repo", repo.Key(), "err", err)
		} else if v.N > 0 {
			slog.Info("repo spec saved in the new form", "repo", repo.Key(), "version", v.N)
		}
	}
}
