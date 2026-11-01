package video

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var ErrInvalidVideo = errors.New("invalid video")

type VideoService struct {
	repo *VideoRepo
}

func NewVideoService(repo *VideoRepo) *VideoService {
	return &VideoService{repo: repo}
}

func (vs *VideoService) Publish(
	ctx context.Context,
	video *Video,
) error {
	if video == nil {
		return fmt.Errorf("%w: video is required", ErrInvalidVideo)
	}

	if video.AuthorID == 0 || video.Username == "" {
		return fmt.Errorf(
			"%w: author is required",
			ErrInvalidVideo,
		)
	}

	video.Title = strings.TrimSpace(video.Title)
	video.PlayURL = strings.TrimSpace(video.PlayURL)
	video.CoverURL = strings.TrimSpace(video.CoverURL)

	if video.Title == "" ||
		utf8.RuneCountInString(video.Title) > 255 {
		return fmt.Errorf(
			"%w: title must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	if utf8.RuneCountInString(video.Description) > 255 {
		return fmt.Errorf(
			"%w: description must not exceed 255 characters",
			ErrInvalidVideo,
		)
	}

	if video.PlayURL == "" ||
		utf8.RuneCountInString(video.PlayURL) > 255 {
		return fmt.Errorf(
			"%w: play_url must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	if video.CoverURL == "" ||
		utf8.RuneCountInString(video.CoverURL) > 255 {
		return fmt.Errorf(
			"%w: cover_url must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	_, err := vs.repo.CreateVideoWithOutbox(ctx, video, EventTypeVideoPublished)
	return err
}

func (vs *VideoService) GetDetail(
	ctx context.Context,
	id uint,
) (*Video, error) {
	if id == 0 {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidVideo)
	}
	return vs.repo.GetVideoByID(ctx, id)
}
