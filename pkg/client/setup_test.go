package client

import (
	"context"
	"errors"
	"testing"

	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type setupServer struct {
	lumberjackv1.UnimplementedLumberjackServiceServer
	consent *lumberjackv1.SetSetupConsentRequest
	trust   *lumberjackv1.TrustSetupStepsRequest
	get     *lumberjackv1.GetWorktreeSetupRequest
	results []*lumberjackv1.RecordSetupResultRequest
}

func (s *setupServer) SetSetupConsent(_ context.Context, req *lumberjackv1.SetSetupConsentRequest) (*lumberjackv1.SetSetupConsentResponse, error) {
	s.consent = req
	return &lumberjackv1.SetSetupConsentResponse{Accepted: req.GetChecksum() == "current"}, nil
}

func (s *setupServer) TrustSetupSteps(_ context.Context, req *lumberjackv1.TrustSetupStepsRequest) (*lumberjackv1.TrustSetupStepsResponse, error) {
	s.trust = req
	return &lumberjackv1.TrustSetupStepsResponse{Repository: &lumberjackv1.Repository{DirPrefix: req.GetRepository()}}, nil
}

func (s *setupServer) ListOutstandingSetups(_ context.Context, req *lumberjackv1.ListOutstandingSetupsRequest) (*lumberjackv1.ListOutstandingSetupsResponse, error) {
	return &lumberjackv1.ListOutstandingSetupsResponse{
		Setups: []*lumberjackv1.WorktreeSetup{{Repository: req.GetRepository()}},
	}, nil
}

func (s *setupServer) GetWorktreeSetup(_ context.Context, req *lumberjackv1.GetWorktreeSetupRequest) (*lumberjackv1.GetWorktreeSetupResponse, error) {
	s.get = req
	return &lumberjackv1.GetWorktreeSetupResponse{Setup: &lumberjackv1.WorktreeSetup{Command: "make"}}, nil
}

func (s *setupServer) RecordSetupResult(_ context.Context, req *lumberjackv1.RecordSetupResultRequest) (*lumberjackv1.RecordSetupResultResponse, error) {
	s.results = append(s.results, req)
	return &lumberjackv1.RecordSetupResultResponse{}, nil
}

func TestClientSetupConsent(t *testing.T) {
	srv := &setupServer{}
	c := serve(t, srv)
	resp, err := c.SetSetupConsent(context.Background(), "a", "current", "/wt")
	if err != nil || !resp.GetAccepted() {
		t.Errorf("SetSetupConsent = %+v, %v", resp, err)
	}
	if srv.consent.GetRepository() != "a" || srv.consent.GetDirectoryPath() != "/wt" {
		t.Errorf("request = %+v", srv.consent)
	}
	if resp, err := c.SetSetupConsent(context.Background(), "a", "stale", ""); err != nil || resp.GetAccepted() {
		t.Errorf("a stale checksum must come back rejected (%+v, %v)", resp, err)
	}
}

func TestClientTrustSetupSteps(t *testing.T) {
	srv := &setupServer{}
	repo, err := serve(t, srv).TrustSetupSteps(context.Background(), "a", "sha256:abc")
	if err != nil || repo.GetDirPrefix() != "a" {
		t.Fatalf("TrustSetupSteps = %+v, %v", repo, err)
	}
	if srv.trust.GetChecksum() != "sha256:abc" {
		t.Errorf("checksum = %q", srv.trust.GetChecksum())
	}
}

func TestClientWorktreeSetup(t *testing.T) {
	srv := &setupServer{}
	c := serve(t, srv)
	setups, err := c.ListOutstandingSetups(context.Background(), "a")
	if err != nil || len(setups) != 1 || setups[0].GetRepository() != "a" {
		t.Errorf("ListOutstandingSetups = %v, %v", setups, err)
	}
	ws, err := c.GetWorktreeSetup(context.Background(), "a", "/wt")
	if err != nil || ws.GetCommand() != "make" || srv.get.GetDirectoryPath() != "/wt" {
		t.Errorf("GetWorktreeSetup = %v, %v (request %v)", ws, err, srv.get)
	}
}

func TestClientRecordSetupResult(t *testing.T) {
	srv := &setupServer{}
	c := serve(t, srv)
	for _, failure := range []error{nil, errors.New("exit status 1")} {
		if err := c.RecordSetupResult(context.Background(), "a", "/wt", failure); err != nil {
			t.Fatalf("RecordSetupResult: %v", err)
		}
	}
	if len(srv.results) != 2 || srv.results[0].Error != nil || srv.results[1].GetError() != "exit status 1" {
		t.Errorf("results = %v, want a success then the failure", srv.results)
	}
}

func TestClientListOutstandingSetupsToleratesAnOlderDaemon(t *testing.T) {
	c := serveFailing(t, status.Error(codes.Unimplemented, "unknown method"))
	setups, err := c.ListOutstandingSetups(context.Background(), "a")
	if err != nil || len(setups) != 0 {
		t.Errorf("ListOutstandingSetups = %v, %v, want none and no error", setups, err)
	}
}
