package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const tagEntity = "tag"

type Tags struct{ *core }

func (s *Tags) Create(ctx context.Context, actor Actor, tag *storage.Tag) error {
	if err := validate.ValidateTag(tag); err != nil {
		return inputError(err)
	}
	if err := s.Store.CreateTag(ctx, tag); err != nil {
		return StoreError(err, "tag not found", "failed to create tag")
	}
	s.audit.record(ctx, actor, "create", tagEntity, tag.ID, "")
	return nil
}

func (s *Tags) Update(ctx context.Context, actor Actor, tag *storage.Tag) error {
	if err := validate.ValidateTag(tag); err != nil {
		return inputError(err)
	}
	if err := s.Store.UpdateTag(ctx, tag); err != nil {
		return StoreError(err, "tag not found", "failed to update tag")
	}
	s.audit.record(ctx, actor, "update", tagEntity, tag.ID, "")
	return nil
}

func (s *Tags) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteTag(ctx, id); err != nil {
		return StoreError(err, "tag not found", "failed to delete tag")
	}
	s.audit.record(ctx, actor, "delete", tagEntity, id, "")
	return nil
}
