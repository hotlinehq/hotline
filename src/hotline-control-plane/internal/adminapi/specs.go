package adminapi

import (
	"context"

	"hotline-control-plane/internal/specs"
)

func (a api) ListSpecs(ctx context.Context, request ListSpecsRequest) (SpecList, error) {
	latest, err := a.specs.List(ctx, request.OrganizationID)
	return SpecList{Specs: each(latest, specVersionOf)}, err
}

func (a api) ListSpecVersions(ctx context.Context, request ListSpecVersionsRequest) (SpecVersionList, error) {
	versions, err := a.specs.Versions(ctx, request.OrganizationID, request.SpecName)
	return SpecVersionList{Versions: each(versions, specVersionOf)}, refused(err)
}

func (a api) CreateSpecVersion(ctx context.Context, request CreateSpecVersionRequest) (SavedSpecVersion, error) {
	version, isNew, err := a.specs.Save(ctx, callerOf(ctx).User, request.OrganizationID, request.SpecName, request.File)
	if err != nil {
		return SavedSpecVersion{}, refused(err)
	}
	if isNew {
		a.logDone(ctx, "spec version made", callerOf(ctx).User,
			"organization.id", request.OrganizationID.String(), "spec.name", version.Spec, "spec.version", version.Number)
	}
	return SavedSpecVersion{Version: specVersionOf(version), IsNew: isNew}, nil
}

func (a api) GetSpecFile(ctx context.Context, request GetSpecFileRequest) ([]byte, error) {
	document, err := a.specs.Document(ctx, request.OrganizationID, request.SpecName, request.Number)
	return document, refused(err)
}

func (a api) CheckSpec(ctx context.Context, request CheckSpecRequest) error {
	return refused(a.specs.Check(ctx, request.File))
}

func specVersionOf(v specs.Version) SpecVersion {
	return SpecVersion{Spec: v.Spec, Number: v.Number, Size: v.Size, CreatedAt: v.CreatedAt}
}
