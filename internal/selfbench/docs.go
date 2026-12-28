package selfbench

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DocsDataset looks up the stable eval name, never guessing it from the source name.
// A connected source may not have created its first task (and thus the eval) yet.
func (c *Client) DocsDataset(ctx context.Context, source string) (string, bool, error) {
	var out struct {
		Repos []struct {
			FullName    string `json:"fullName"`
			Kind        string `json:"kind"`
			DocsCheck   bool   `json:"docsCheck"`
			DocsDataset string `json:"docsDataset"`
		} `json:"repos"`
	}
	err := c.do(ctx, http.MethodGet, "/api/orgs/"+url.PathEscape(c.Org)+"/repos", nil, &out)
	if err != nil {
		return "", false, fmt.Errorf("looking up Documentation Review for %s: %w", source, err)
	}
	if out.Repos == nil {
		return "", false, fmt.Errorf("SelfBench returned no repository list for %s", c.Org)
	}
	for _, r := range out.Repos {
		if !strings.EqualFold(r.FullName, source) || r.Kind == "eval" {
			continue
		}
		if r.DocsDataset == "" && !r.DocsCheck {
			break
		}
		if !strings.HasPrefix(r.DocsDataset, "evals/") || r.DocsDataset == "evals/" {
			return "", false, fmt.Errorf("missing or invalid Documentation Review dataset for %s", source)
		}
		for _, target := range out.Repos {
			if target.Kind == "eval" && target.FullName == r.DocsDataset {
				return r.DocsDataset, true, nil
			}
		}
		return r.DocsDataset, false, nil
	}
	return "", false, nil
}

// CreateDataset is only called by tasks add, never by a check or a read.
func (c *Client) CreateDataset(ctx context.Context, dataset string) error {
	err := c.do(ctx, http.MethodPost, "/api/orgs/"+url.PathEscape(c.Org)+"/evals", map[string]string{"name": strings.TrimPrefix(dataset, "evals/")}, nil)
	if IsStatus(err, http.StatusConflict) { // Another author may have created it concurrently.
		if ok, _ := c.Connected(ctx, dataset); ok {
			return nil
		}
	}
	return err
}
