package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

const maxJSONBodyBytes = 64 * 1024

func DecodeStrictJSON(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			JSONError(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds maximum allowed size")
			return err
		}
		JSONError(c, http.StatusBadRequest, "INVALID_JSON", "Request body must be valid JSON without unknown fields")
		return err
	}

	if err := dec.Decode(&struct{}{}); err != io.EOF {
		JSONError(c, http.StatusBadRequest, "INVALID_JSON", "Request body must contain a single JSON object")
		return errors.New("multiple json values")
	}
	return nil
}
