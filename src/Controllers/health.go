package Controllers

import (
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

const healthTimeLayout = "2006-01-02 15:04:05"

func GetHealthData(c *gin.Context) {
	now := time.Now()
	start := now.Add(-time.Hour)
	end := now

	if s := c.Query("start"); s != "" {
		t, err := time.ParseInLocation(healthTimeLayout, s, time.Local)
		if err != nil {
			Middlewares.Fail(c, http.StatusBadRequest, "invalid start format, expected: 2006-01-02 15:04:05")
			c.Abort()
			return
		}
		start = t
	}

	if e := c.Query("end"); e != "" {
		t, err := time.ParseInLocation(healthTimeLayout, e, time.Local)
		if err != nil {
			Middlewares.Fail(c, http.StatusBadRequest, "invalid end format, expected: 2006-01-02 15:04:05")
			c.Abort()
			return
		}
		end = t
	}

	if end.Before(start) {
		Middlewares.Fail(c, http.StatusBadRequest, "end must be after start")
		c.Abort()
		return
	}

	c.JSON(http.StatusOK, Services.ReadHealthData(start, end))
}

// GetDiskUsage returns the last disk usage measurement broken down by owner. Before the first
// measurement finishes, measured_at is null and there are no slices.
func GetDiskUsage(c *gin.Context) {
	usage := Services.LatestDiskUsage()
	if usage == nil {
		c.JSON(http.StatusOK, gin.H{"measured_at": nil, "total": 0, "slices": []Services.DiskSlice{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"measured_at": Services.LocalizeTime(c, usage.MeasuredAt),
		"total":       usage.Total,
		"slices":      usage.Slices(),
	})
}
