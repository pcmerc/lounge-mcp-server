package web

import (
	"context"
	"fmt"
	"time"

	"mcpserver/internal/chat"
)

// Upload allowance (audit M6): what each person may upload per day (photos,
// profile pictures, project files), counted in the usage table. Admins are
// exempt. The media disk also keeps a free-space floor (media.CheckSpace).
var dailyUploadBytes int64 = 2 << 30

// chargeUpload checks that n more bytes fit today's allowance; record adds them once saved.
func (g *Gateway) chargeUpload(ctx context.Context, me *chat.User, n int64) (record func(), err error) {
	if me.IsAdmin {
		return func() {}, nil
	}
	day := time.Now().UTC().Format("2006-01-02")
	scope := "uploads:" + me.ID
	used, err := g.chat.Store().GetUsage(ctx, scope, day)
	if err != nil {
		return nil, err
	}
	if used.InputTokens+n > dailyUploadBytes {
		return nil, fmt.Errorf("that's more than you can upload in a day (%d MB); try again tomorrow", dailyUploadBytes>>20)
	}
	return func() { _ = g.chat.Store().AddUsage(context.Background(), scope, day, chat.TokenCount{In: int(n)}) }, nil
}
