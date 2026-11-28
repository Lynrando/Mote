package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (c *Client) ListNoteComments(ctx context.Context, noteRef, status string) ([]model.CommentThread, error) {
	path := "/api/v1/notes/" + url.PathEscape(noteRef) + "/comments"
	if status != "" {
		vals := url.Values{}
		vals.Set("status", status)
		path += "?" + vals.Encode()
	}
	var out struct {
		Threads []model.CommentThread `json:"threads"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Threads == nil {
		return []model.CommentThread{}, nil
	}
	return out.Threads, nil
}

func (c *Client) GetCommentThread(ctx context.Context, threadRef string) (*model.CommentThread, error) {
	var out model.CommentThread
	path := "/api/v1/comments/" + url.PathEscape(threadRef)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateNoteComment(ctx context.Context, noteRef string, in noteops.CreateCommentInput) (*model.CommentThread, error) {
	var out model.CommentThread
	path := "/api/v1/notes/" + url.PathEscape(noteRef) + "/comments"
	if err := c.doJSON(ctx, http.MethodPost, path, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ReplyCommentThread(ctx context.Context, threadRef, author, body string) (*model.CommentThread, error) {
	var out model.CommentThread
	path := "/api/v1/comments/" + url.PathEscape(threadRef) + "/replies"
	payload := map[string]string{
		"author": author,
		"body":   body,
	}
	if err := c.doJSON(ctx, http.MethodPost, path, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) ResolveCommentThread(ctx context.Context, threadRef string, resolved bool, actor string) (*model.CommentThread, error) {
	var out model.CommentThread
	path := "/api/v1/comments/" + url.PathEscape(threadRef) + "/resolve"
	payload := map[string]any{
		"resolved": resolved,
		"actor":    actor,
	}
	if err := c.doJSON(ctx, http.MethodPost, path, payload, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) EditCommentMessage(ctx context.Context, msgRef, body string) (*model.CommentThread, error) {
	var out model.CommentThread
	path := "/api/v1/comments/messages/" + url.PathEscape(msgRef)
	if err := c.doJSON(ctx, http.MethodPatch, path, map[string]string{"body": body}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) DeleteComment(ctx context.Context, ref string) (*noteops.DeleteCommentResult, error) {
	var out noteops.DeleteCommentResult
	path := "/api/v1/comments/" + url.PathEscape(ref)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
