package asset

import (
	"errors"
	"testing"
)

func TestAssetValidate(t *testing.T) {
	decimals := int16(18)
	valid := Asset{
		ID: "asset-1", Kind: string(KindToken), Name: "Example", Symbol: "EX",
		ChainID: "eip155:1", ContractAddress: "0xAbC", Decimals: &decimals,
	}
	tests := []struct {
		name    string
		edit    func(*Asset)
		wantErr bool
	}{
		{name: "valid token", edit: func(*Asset) {}},
		{name: "missing id", edit: func(a *Asset) { a.ID = " " }, wantErr: true},
		{name: "unknown kind", edit: func(a *Asset) { a.Kind = "coin" }, wantErr: true},
		{name: "partial contract identity", edit: func(a *Asset) { a.ContractAddress = "" }, wantErr: true},
		{name: "negative decimals", edit: func(a *Asset) { n := int16(-1); a.Decimals = &n }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := valid
			tt.edit(&got)
			err := got.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestIdentityForUsesChainAndContractNotTicker(t *testing.T) {
	a := Asset{ID: "a", Kind: "token", Name: "One", Symbol: "SAME", ChainID: "chain-a", ContractAddress: "0xABC"}
	b := Asset{ID: "b", Kind: "token", Name: "Two", Symbol: "SAME", ChainID: "chain-b", ContractAddress: "0xABC"}

	left, err := IdentityFor(a)
	if err != nil {
		t.Fatal(err)
	}
	right, err := IdentityFor(b)
	if err != nil {
		t.Fatal(err)
	}
	if left == right {
		t.Fatal("same contract string on different chains must not share identity")
	}
}

func TestIdentityForRequiresProviderMappingWithoutContract(t *testing.T) {
	a := Asset{ID: "btc", Kind: "native", Name: "Bitcoin", Symbol: "BTC"}
	_, err := IdentityFor(a)
	if !errors.Is(err, ErrProviderIdentityRequired) {
		t.Fatalf("IdentityFor() error = %v, want provider mapping requirement", err)
	}
}

func TestContractIdentityPreservesChainNormalizedAddress(t *testing.T) {
	got, err := ContractIdentity("eip155:1", "0xAbCd")
	if err != nil {
		t.Fatal(err)
	}
	if got.ContractAddress != "0xAbCd" {
		t.Fatalf("contract address = %q, want case-preserved canonical value", got.ContractAddress)
	}
}

func TestContractIdentityRejectsWhitespace(t *testing.T) {
	if _, err := ContractIdentity(" eip155:1", "0xAbCd"); err == nil {
		t.Fatal("expected surrounding whitespace in chain id to be rejected")
	}
	if _, err := ContractIdentity("eip155:1", "0xAbCd "); err == nil {
		t.Fatal("expected surrounding whitespace in address to be rejected")
	}
}

func TestProviderIdentityIsProviderScoped(t *testing.T) {
	left, err := ProviderIdentity("provider-a", "asset-1")
	if err != nil {
		t.Fatal(err)
	}
	right, err := ProviderIdentity("provider-b", "asset-1")
	if err != nil {
		t.Fatal(err)
	}
	if left == right {
		t.Fatal("external IDs from different providers must remain distinct")
	}
}
