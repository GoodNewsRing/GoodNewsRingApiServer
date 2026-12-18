package handlers

import "testing"

func TestGitHubMetricValue(t *testing.T) {
	counts := GitHubRepoCounts{
		Stars:    11,
		Forks:    22,
		Watchers: 33,
		Issues:   44,
		PullReqs: 55,
	}
	cases := []struct {
		metricType string
		want       float64
		ok         bool
	}{
		{metricType: "github_star", want: 11, ok: true},
		{metricType: "github_fork", want: 22, ok: true},
		{metricType: "github_watch", want: 33, ok: true},
		{metricType: "github_issue", want: 44, ok: true},
		{metricType: "github_pr", want: 55, ok: true},
		{metricType: "github_size", want: 0, ok: false},
		{metricType: "", want: 0, ok: false},
		{metricType: "http_api", want: 0, ok: false},
	}

	for _, tc := range cases {
		got, ok := GitHubMetricValue(tc.metricType, counts)
		if ok != tc.ok || got != tc.want {
			t.Errorf("GitHubMetricValue(%q) = (%v, %v), want (%v, %v)", tc.metricType, got, ok, tc.want, tc.ok)
		}
		if isGitHubMetricType(tc.metricType) != tc.ok {
			t.Errorf("isGitHubMetricType(%q) = %v, want %v", tc.metricType, !tc.ok, tc.ok)
		}
	}
}
