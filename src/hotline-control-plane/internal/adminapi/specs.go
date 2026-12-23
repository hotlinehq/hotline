package adminapi

import (
	"context"
	"slices"
	"uuid"

	"hotline-control-plane/internal/operation"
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

// The most that one reply lists.
const (
	maxDifferences = 2000
	maxCallsOfOne  = 50
)

func (a api) ListSpecDifferences(ctx context.Context, request ListSpecDifferencesRequest) (SpecDifferenceList, error) {
	all, err := a.specs.Differences(ctx, request.OrganizationID, request.From, request.SpecVersionID)
	breaking := 0
	for _, one := range all {
		if one.IsBreaking {
			breaking++
		}
	}
	return SpecDifferenceList{
		Total: len(all), Breaking: breaking, Differences: each(all[:min(len(all), maxDifferences)], specDifferenceOf),
	}, refused(err)
}

func specDifferenceOf(one specs.Difference) SpecDifference {
	return SpecDifference{
		Kind: SpecDifferenceKind(one.Kind), Breaking: one.IsBreaking, Place: orNone(one.Place), Text: one.Text,
		Before: orNone(one.Before), After: orNone(one.After),
		Calls: one.Calls[:min(len(one.Calls), maxCallsOfOne)], CallCount: len(one.Calls),
	}
}

// orNone leaves an empty text out of a reply.
func orNone(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func (a api) CheckSpecVersion(ctx context.Context, request CheckSpecVersionRequest) (SpecVersion, error) {
	version, err := a.specs.StartCheck(ctx, callerOf(ctx).User, request.OrganizationID, request.SpecVersionID)
	if err != nil {
		return SpecVersion{}, refused(err)
	}
	a.logSpec(ctx, "spec version check asked for", version)
	return specVersionOf(version), nil
}

// linkedFile is what a download link is for, as it is signed.
type linkedFile struct {
	Organization, Version uuid.UUID
	File                  SpecFile
}

func (f linkedFile) signed() []byte {
	return slices.Concat(f.Organization[:], f.Version[:], []byte(f.File))
}

// linkedFileOf reads what was signed.
func linkedFileOf(signed []byte) linkedFile {
	return linkedFile{uuid.UUID(signed[:16]), uuid.UUID(signed[16:32]), SpecFile(signed[32:])}
}

func (a api) CreateSpecDownloadLink(ctx context.Context, request CreateSpecDownloadLinkRequest) (SpecDownloadLink, error) {
	version, err := a.specs.Version(ctx, request.OrganizationID, request.SpecVersionID)
	switch {
	case err != nil:
	case version.Size == 0:
		err = specs.ErrNoFile
	case request.Body.File == Converted && len(version.Changes) == 0:
		err = specs.ErrNotConverted
	}
	if err != nil {
		return SpecDownloadLink{}, refused(err)
	}
	a.logSpec(ctx, "spec download link asked for", version)
	token, ends, err := a.users.SignLink(ctx, linkedFile{version.Organization, version.ID, request.Body.File}.signed())
	return SpecDownloadLink{URL: "/api/v1/spec-downloads/" + token, EndsAt: ends}, err
}

func (a api) DownloadSpecFile(ctx context.Context, request DownloadSpecFileRequest) (operation.NamedFile, error) {
	of, err := a.downloadOf(ctx, request.DownloadToken)
	var download specs.Download
	if err == nil {
		read := map[SpecFile]func(ctx context.Context, organization, version uuid.UUID) (specs.Download, error){
			Original: a.specs.File, Converted: a.specs.ConvertedFile, Joined: a.specs.JoinedFile,
		}[of.File]
		download, err = read(ctx, of.Organization, of.Version)
	}
	return operation.NamedFile{Name: download.Name, Content: download.File}, refused(err)
}

// downloadOf is what a download link is for.
func (a api) downloadOf(ctx context.Context, token string) (linkedFile, error) {
	what, err := a.users.ReadLink(ctx, token)
	if err != nil {
		return linkedFile{}, refused(err)
	}
	return linkedFileOf(what), nil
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
	return SpecVersion{ID: v.ID, SpecID: v.Spec, SpecName: v.SpecName, Number: v.Number, State: SpecState(v.State), ImportedFrom: orNone(v.ImportedFrom), Problems: v.Problems, Changes: v.Changes, Size: v.Size, CreatedAt: v.CreatedAt}
}
