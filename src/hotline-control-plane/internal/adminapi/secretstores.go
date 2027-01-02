package adminapi

import (
	"context"
	"uuid"

	"hotline-control-plane/internal/proxyconfigs"
)

func (a api) ListSecretStores(ctx context.Context, _ ListSecretStoresRequest) (SecretStoreList, error) {
	stores, err := a.configs.SecretStores(ctx, organizationIn(ctx))
	return SecretStoreList{SecretStores: each(stores, secretStoreOf)}, err
}

func (a api) CreateSecretStore(ctx context.Context, request CreateSecretStoreRequest) (SecretStore, error) {
	created, err := a.configs.CreateSecretStore(ctx, byOf(ctx), organizationIn(ctx), request.Body.Name, request.Body.Settings)
	return a.savedSecretStore(ctx, created, err)
}

func (a api) GetSecretStore(ctx context.Context, request GetSecretStoreRequest) (SecretStore, error) {
	found, err := a.configs.GetSecretStore(ctx, organizationIn(ctx), request.SecretStoreID)
	return secretStoreOf(found), refused(err)
}

func (a api) ChangeSecretStore(ctx context.Context, request ChangeSecretStoreRequest) (SecretStore, error) {
	body := request.Body
	changed, err := a.configs.ChangeSecretStore(ctx, byOf(ctx), organizationIn(ctx), request.SecretStoreID, body.Version, body.Name, body.Settings)
	return a.savedSecretStore(ctx, changed, err)
}

func (a api) savedSecretStore(ctx context.Context, saved proxyconfigs.SecretStore, err error) (SecretStore, error) {
	if err != nil {
		return SecretStore{}, refused(err)
	}
	a.logDone(ctx, "secret store saved", byOf(ctx), "secret_store.id", saved.ID.String(), "secret_store.version", saved.Version)
	return secretStoreOf(saved), nil
}

func (a api) DeleteSecretStore(ctx context.Context, request DeleteSecretStoreRequest) error {
	if err := a.configs.DeleteSecretStore(ctx, byOf(ctx), organizationIn(ctx), request.SecretStoreID); err != nil {
		return refused(err)
	}
	a.logDone(ctx, "secret store deleted", byOf(ctx), "secret_store.id", request.SecretStoreID.String())
	return nil
}

func secretStoreOf(store proxyconfigs.SecretStore) SecretStore {
	return SecretStore{ID: store.ID, Name: store.Name, Settings: store.Settings, Version: store.Version, ChangedAt: store.ChangedAt}
}

// named are secret stores that a proxy config names by their IDs, for a save
// to fill with copies.
func named(ids *[]uuid.UUID) []proxyconfigs.SecretStore {
	return each(orZero(ids), func(id uuid.UUID) proxyconfigs.SecretStore { return proxyconfigs.SecretStore{ID: id} })
}
