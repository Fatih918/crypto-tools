package asset

import "testing"

func candidate(provider, external, chain, address, symbol string) Candidate {
	return Candidate{ProviderID: provider, ExternalID: external, Kind: KindToken, Name: "Example", Symbol: symbol, ChainID: chain, ContractAddress: address}
}

func canonical(id, chain, address, symbol string) Asset {
	return Asset{ID: id, Kind: string(KindToken), Name: "Example", Symbol: symbol, ChainID: chain, ContractAddress: address}
}

func TestResolveCandidatesMatchesExactContractIdentity(t *testing.T) {
	input := []Candidate{candidate("provider-a", "asset-1", "eip155:1", "0xAbC", "AAA")}
	decisions, err := ResolveCandidates(input, []Asset{canonical("canonical-1", "eip155:1", "0xAbC", "OTHER")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := decisions[0]
	if got.Status != ResolutionMatchedContract || got.AssetID != "canonical-1" || got.MatchedBy != "chain_contract" {
		t.Fatalf("unexpected decision: %+v", got)
	}
}

func TestResolveCandidatesNeverMatchesBySymbol(t *testing.T) {
	decisions, err := ResolveCandidates([]Candidate{candidate("provider-a", "asset-1", "", "", "BTC")}, []Asset{canonical("canonical-1", "", "", "BTC")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionUnresolved {
		t.Fatalf("status = %q, want unresolved", decisions[0].Status)
	}
}

func TestResolveCandidatesUsesProviderScopedMapping(t *testing.T) {
	input := []Candidate{candidate("provider-a", "asset-1", "", "", "COIN")}
	assets := []Asset{canonical("canonical-1", "", "", "COIN")}
	mappings := []ProviderMapping{{ProviderID: "provider-a", ExternalID: "asset-1", AssetID: "canonical-1"}}
	decisions, err := ResolveCandidates(input, assets, mappings)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionMatchedProvider || decisions[0].AssetID != "canonical-1" {
		t.Fatalf("unexpected decision: %+v", decisions[0])
	}
}

func TestResolveCandidatesDetectsMappingContractConflict(t *testing.T) {
	input := []Candidate{candidate("provider-a", "asset-1", "eip155:1", "0xAAA", "AAA")}
	assets := []Asset{canonical("canonical-a", "eip155:1", "0xAAA", "AAA"), canonical("canonical-b", "eip155:1", "0xBBB", "BBB")}
	mappings := []ProviderMapping{{ProviderID: "provider-a", ExternalID: "asset-1", AssetID: "canonical-b"}}
	decisions, err := ResolveCandidates(input, assets, mappings)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionConflict || decisions[0].AssetID != "canonical-b" {
		t.Fatalf("unexpected decision: %+v", decisions[0])
	}
}

func TestResolveCandidatesMarksDuplicateContractCandidatesDeterministically(t *testing.T) {
	input := []Candidate{candidate("provider-b", "b-2", "eip155:1", "0xABC", "B"), candidate("provider-a", "a-1", "eip155:1", "0xABC", "A")}
	decisions, err := ResolveCandidates(input, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionDuplicate || decisions[0].RelatedExternalID != "provider-a:a-1" {
		t.Fatalf("first decision = %+v, want duplicate referencing stable primary", decisions[0])
	}
	if decisions[1].Status != ResolutionProposedNew {
		t.Fatalf("primary decision = %+v, want proposed new", decisions[1])
	}
}

func TestResolveCandidatesReportsAmbiguousProviderMapping(t *testing.T) {
	input := []Candidate{candidate("provider-a", "asset-1", "", "", "COIN")}
	assets := []Asset{canonical("canonical-a", "", "", "A"), canonical("canonical-b", "", "", "B")}
	mappings := []ProviderMapping{{ProviderID: "provider-a", ExternalID: "asset-1", AssetID: "canonical-a"}, {ProviderID: "provider-a", ExternalID: "asset-1", AssetID: "canonical-b"}}
	decisions, err := ResolveCandidates(input, assets, mappings)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionAmbiguous {
		t.Fatalf("status = %q, want ambiguous", decisions[0].Status)
	}
}

func TestResolveCandidatesRejectsDanglingProviderMapping(t *testing.T) {
	_, err := ResolveCandidates(nil, nil, []ProviderMapping{{ProviderID: "provider-a", ExternalID: "asset-1", AssetID: "missing"}})
	if err == nil {
		t.Fatal("expected dangling mapping to be rejected")
	}
}

func TestResolveCandidatesReportsDuplicateCanonicalContractIdentity(t *testing.T) {
	input := []Candidate{candidate("provider-a", "asset-1", "eip155:1", "0xABC", "A")}
	assets := []Asset{canonical("canonical-a", "eip155:1", "0xABC", "A"), canonical("canonical-b", "eip155:1", "0xABC", "B")}
	decisions, err := ResolveCandidates(input, assets, nil)
	if err != nil {
		t.Fatal(err)
	}
	if decisions[0].Status != ResolutionAmbiguous {
		t.Fatalf("status = %q, want ambiguous", decisions[0].Status)
	}
}
