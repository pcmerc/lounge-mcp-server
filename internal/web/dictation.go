package web

import (
	"errors"
	"io"
	"net/http"

	"mcpserver/internal/chat"
	"mcpserver/internal/stt"
)

// handleTranscribe: POST /ui/transcribe with a WAV recording as the body
// (the browser records 16 kHz mono). Returns {"text": ...}. Nothing is
// stored: the audio goes to the person's speech recognition server and the
// text comes back to them.
func (g *Gateway) handleTranscribe(w http.ResponseWriter, r *http.Request, me *chat.User) {
	bodyDeadline(w, uploadReadTime)
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	partial := r.URL.Query().Get("partial") == "1" // live words while still talking
	lim := g.dictations
	if partial {
		lim = g.dictationPeeks
	}
	if lim.blocked(me.ID) {
		fail(http.StatusTooManyRequests, "That's a lot of dictation for one hour. Try again a bit later.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, stt.MaxAudioBytes))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		fail(http.StatusRequestEntityTooLarge, "That recording is too long. Keep it under 10 minutes.")
		return
	case err != nil:
		fail(http.StatusBadRequest, "The recording didn't arrive in one piece. Try again.")
		return
	}
	lim.fail(me.ID) // counts recordings, not failures
	transcribe := g.chat.Transcribe
	if partial {
		transcribe = g.chat.TranscribePartial
	}
	res, err := transcribe(r.Context(), me.ID, data)
	if err != nil {
		var ie *chat.InputError
		if errors.As(err, &ie) {
			fail(http.StatusBadRequest, capitalize(ie.Msg)+".")
			return
		}
		fail(http.StatusBadGateway, capitalize(err.Error())+".")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
