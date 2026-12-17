package azsignin

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// activityLogAPI is the Activity Log's API version.
const activityLogAPI = "2015-04-01"

// ActivityEvent is one change recorded in a subscription's Activity Log.
type ActivityEvent struct {
	Time      time.Time
	Operation string // e.g. Microsoft.ContainerService/managedClusters/agentPools/write
	Name      string // Azure's wording, e.g. "Create or Update Agent Pool"
	Status    string // Succeeded or Failed
	Caller    string
	Resource  string // the resource's ARM id
}

// ActivityLog lists the writes, deletes and actions on a resource (or, with
// resourceGroup set and resourceID empty, in a resource group) between from
// and to, newest first, at most max of them. Azure keeps 90 days. Reading it
// needs Microsoft.Insights/eventtypes/values/read, which Reader has.
func (c *Client) ActivityLog(ctx context.Context, s *Session, sub, resourceID, resourceGroup string, from, to time.Time, max int) ([]ActivityEvent, error) {
	filter := fmt.Sprintf("eventTimestamp ge '%s' and eventTimestamp le '%s'", from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339))
	switch {
	case resourceID != "":
		filter += " and resourceUri eq '" + odata(resourceID) + "'"
	case resourceGroup != "":
		filter += " and resourceGroupName eq '" + odata(resourceGroup) + "'"
	default:
		return nil, fmt.Errorf("no resource to read the Activity Log for")
	}
	q := url.Values{
		"api-version": {activityLogAPI},
		"$filter":     {filter},
		"$select":     {"eventTimestamp,operationName,status,caller,resourceId,category"},
	}
	next := c.ARM + "/subscriptions/" + url.PathEscape(sub) + "/providers/Microsoft.Insights/eventtypes/management/values?" + q.Encode()
	var out []ActivityEvent
	for page := 0; page < 5 && next != "" && len(out) < max; page++ {
		var res struct {
			Value []struct {
				EventTimestamp time.Time `json:"eventTimestamp"`
				OperationName  struct {
					Value          string `json:"value"`
					LocalizedValue string `json:"localizedValue"`
				} `json:"operationName"`
				Status struct {
					Value string `json:"value"`
				} `json:"status"`
				Category struct {
					Value string `json:"value"`
				} `json:"category"`
				Caller     string `json:"caller"`
				ResourceID string `json:"resourceId"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := c.armGet(ctx, s, next, &res); err != nil {
			return out, err
		}
		for _, v := range res.Value {
			op := strings.ToLower(v.OperationName.Value)
			// Each operation is logged as Started, Accepted and Succeeded:
			// keep the outcome. Reads and credential listings are not changes.
			if (v.Status.Value != "Succeeded" && v.Status.Value != "Failed") || !strings.EqualFold(v.Category.Value, "Administrative") ||
				strings.HasSuffix(op, "/read") || strings.Contains(op, "/list") {
				continue
			}
			if len(out) < max {
				out = append(out, ActivityEvent{Time: v.EventTimestamp.UTC(), Operation: v.OperationName.Value, Name: v.OperationName.LocalizedValue,
					Status: v.Status.Value, Caller: v.Caller, Resource: v.ResourceID})
			}
		}
		next = res.NextLink
	}
	return out, nil
}

// odata escapes a value for a quoted OData string.
func odata(s string) string { return strings.ReplaceAll(s, "'", "''") }
