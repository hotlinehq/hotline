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
	versions, err := a.specs.Versions(ctx, request.OrganizationID, request.SpecID)
	return SpecVersionList{Versions: each(versions, specVersionOf)}, refused(err)
}

func (a api) CreateSpec(ctx context.Context, request CreateSpecRequest) (StartedSpecVersion, error) {
	upload, err := a.specs.Create(ctx, callerOf(ctx).User, request.OrganizationID, request.Body.Name, addressIn(request.Body.From))
	if err != nil {
		return StartedSpecVersion{}, refused(err)
	}
	a.logSpec(ctx, "spec created", upload.Version)
	return startedOf(upload), nil
}

func (a api) StartSpecVersion(ctx context.Context, request StartSpecVersionRequest) (StartedSpecVersion, error) {
	var from *SpecSource
	if request.Body != nil {
		from = request.Body.From
	}
	upload, err := a.specs.Start(ctx, callerOf(ctx).User, request.OrganizationID, request.SpecID, addressIn(from))
	if err != nil {
		return StartedSpecVersion{}, refused(err)
	}
	a.logSpec(ctx, "spec version started", upload.Version)
	return startedOf(upload), nil
}

func (a api) UploadSpecFile(ctx context.Context, request UploadSpecFileRequest) error {
	return refused(a.specs.StoreFile(ctx, request.UploadToken, request.File))
}

func (a api) GetSpecVersion(ctx context.Context, request GetSpecVersionRequest) (SpecVersion, error) {
	version, err := a.specs.Version(ctx, request.OrganizationID, request.SpecVersionID)
	return specVersionOf(version), refused(err)
}

func (a api) CheckSpecVersion(ctx context.Context, request CheckSpecVersionRequest) (SpecVersion, error) {
	version, err := a.specs.StartCheck(ctx, callerOf(ctx).User, request.OrganizationID, request.SpecVersionID)
	if err != nil {
		return SpecVersion{}, refused(err)
	}
	a.logSpec(ctx, "spec version check asked for", version)
	return specVersionOf(version), nil
}

func (a api) GetSpecFile(ctx context.Context, request GetSpecFileRequest) ([]byte, error) {
	file, err := a.specs.File(ctx, request.OrganizationID, request.SpecVersionID)
	return file, refused(err)
}

func (a api) GetConvertedSpecFile(ctx context.Context, request GetConvertedSpecFileRequest) ([]byte, error) {
	file, err := a.specs.ConvertedFile(ctx, request.OrganizationID, request.SpecVersionID)
	return file, refused(err)
}

func (a api) logSpec(ctx context.Context, change string, version specs.Version) {
	a.logDone(ctx, change, callerOf(ctx).User,
		"organization.id", version.Organization.String(), "spec.id", version.Spec.String(), "spec.name", version.SpecName, "spec.version", version.Number)
}

// addressIn is empty when a spec is not imported.
func addressIn(from *SpecSource) string {
	if from == nil {
		return ""
	}
	return from.URL
}

func startedOf(u specs.Upload) StartedSpecVersion {
	started := StartedSpecVersion{Version: specVersionOf(u.Version)}
	if u.Token != "" {
		started.UploadURL, started.UploadEndsAt = new("/api/v1/spec-uploads/"+u.Token), &u.EndsAt
	}
	return started
}

func specVersionOf(v specs.Version) SpecVersion {
	var importedFrom *string
	if v.ImportedFrom != "" {
		importedFrom = &v.ImportedFrom
	}
	return SpecVersion{ID: v.ID, SpecID: v.Spec, SpecName: v.SpecName, Number: v.Number, State: SpecState(v.State), ImportedFrom: importedFrom, Problems: v.Problems, Changes: v.Changes, Size: v.Size, CreatedAt: v.CreatedAt}
}
