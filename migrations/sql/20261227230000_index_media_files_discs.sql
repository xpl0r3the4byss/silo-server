-- +goose NO TRANSACTION

-- +goose Up
-- Every card counts its item's numbered disc images for the disc badge. A
-- series can own thousands of files and few items own a disc, so the partial
-- index answers most cards without reading a file. Dropping first clears an
-- invalid index left by an interrupted run.
DROP INDEX CONCURRENTLY IF EXISTS public.idx_media_files_discs;
CREATE INDEX CONCURRENTLY idx_media_files_discs
    ON public.media_files (content_id)
    WHERE presentation_kind = 'disc';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS public.idx_media_files_discs;
