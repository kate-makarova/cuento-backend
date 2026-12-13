package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// ActivationRequest is the optional body of /character/accept/:id and /character/activate/:id.
type ActivationRequest struct {
	ReclaimWanted bool `json:"reclaim_wanted"`
}

// bindActivationRequest reads the optional body; an empty body means no re-claim.
func bindActivationRequest(c *gin.Context) (ActivationRequest, bool) {
	var req ActivationRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid request body: "+err.Error())
		c.Abort()
		return req, false
	}
	return req, true
}

// restoreWantedClaim applies Services.RestoreWantedClaimInTx and writes the error
// response itself; it returns false when the request has failed.
func restoreWantedClaim(c *gin.Context, tx *sql.Tx, link *Services.WantedClaimLink, reclaim bool) bool {
	var err error
	if link == nil {
		if reclaim {
			err = Services.ErrWantedNotAvailable
		}
	} else {
		err = Services.RestoreWantedClaimInTx(tx, link, reclaim)
	}
	if errors.Is(err, Services.ErrWantedNotAvailable) {
		Middlewares.Fail(c, http.StatusConflict, "The wanted character is no longer available")
		c.Abort()
		return false
	}
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return false
	}
	return true
}

type wantedReclaimItem struct {
	Id   int    `json:"id"`
	Name string `json:"name"`
}

// GetCharacterWantedReclaim returns the wanted listing the character could claim
// again on activation, or null when there is none or it is not active and free.
func GetCharacterWantedReclaim(c *gin.Context, db *sql.DB) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		Middlewares.Fail(c, http.StatusBadRequest, "Invalid character ID")
		c.Abort()
		return
	}

	link, err := Services.FindWantedClaimLink(db, id)
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}

	var item *wantedReclaimItem
	if link.Reclaimable() {
		item = &wantedReclaimItem{Id: link.WantedCharacterID, Name: link.WantedName}
	}
	c.JSON(http.StatusOK, gin.H{"wanted_character": item})
}
