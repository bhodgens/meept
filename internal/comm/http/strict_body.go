package http

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/bhodgens/meept/internal/strictjson"
)

// readStrictJSON reads and decodes a JSON request body through the strictjson
// seam policy for seam. It mirrors readJSON's MaxBytesReader limit and 400
// response on failure; unknown JSON keys follow strictjson.Policy(seam)
// (lenient, warn, or strict via MEEPT_STRICT_DECODE).
//
// On a strict-policy unknown-field rejection the response error is
// "invalid body: <err>"; malformed or oversized bodies keep readJSON's
// "invalid request body" message.
func (s *Server) readStrictJSON(w http.ResponseWriter, r *http.Request, dst any, seam string) bool {
	body, ok := s.readBodyBytes(w, r)
	if !ok {
		return false
	}
	return s.decodeStrictJSON(w, body, dst, seam)
}

// readOptionalStrictJSON is readStrictJSON for handlers whose request body is
// optional: an empty or absent body is skipped without writing a response, and
// a non-empty body is decoded with the same limit and error mapping as
// readStrictJSON. It returns false when a 400 was written (the caller must
// return); true otherwise.
func (s *Server) readOptionalStrictJSON(w http.ResponseWriter, r *http.Request, dst any, seam string) bool {
	body, ok := s.readBodyBytes(w, r)
	if !ok {
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return true
	}
	return s.decodeStrictJSON(w, body, dst, seam)
}

func (s *Server) readBodyBytes(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	return body, true
}

func (s *Server) decodeStrictJSON(w http.ResponseWriter, body []byte, dst any, seam string) bool {
	if _, err := strictjson.Decode(body, dst, strictjson.Policy(seam)); err != nil {
		if unknown, ok := errors.AsType[*strictjson.UnknownFieldsError](err); ok {
			s.writeError(w, http.StatusBadRequest, "invalid body: "+unknown.Error())
			return false
		}
		s.writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}
