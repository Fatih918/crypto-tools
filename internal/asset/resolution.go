package asset

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

type ResolutionStatus string

const (
	ResolutionMatchedContract ResolutionStatus = "matched_contract"
	ResolutionMatchedProvider ResolutionStatus = "matched_provider"
	ResolutionProposedNew     ResolutionStatus = "proposed_new"
	ResolutionDuplicate       ResolutionStatus = "duplicate_candidate"
	ResolutionAmbiguous       ResolutionStatus = "ambiguous"
	ResolutionConflict        ResolutionStatus = "conflict"
	ResolutionUnresolved      ResolutionStatus = "unresolved"
)

// Candidate is provider-scoped discovery data entering identity resolution.
type Candidate struct {
	ProviderID      string
	ExternalID      string
	Kind            Kind
	Name            string
	Symbol          string
	ChainID         string
	ContractAddress string
	Decimals        *int16
}

func (c Candidate) Validate() error {
	if strings.TrimSpace(c.ProviderID) == "" || c.ProviderID != strings.TrimSpace(c.ProviderID) {
		return errors.New("candidate provider id is required and must be trimmed")
	}
	if strings.TrimSpace(c.ExternalID) == "" || c.ExternalID != strings.TrimSpace(c.ExternalID) {
		return errors.New("candidate external id is required and must be trimmed")
	}
	probe := Asset{
		ID: "candidate", Kind: string(c.Kind), Name: c.Name, Symbol: c.Symbol,
		ChainID: c.ChainID, ContractAddress: c.ContractAddress, Decimals: c.Decimals,
	}
	if err := probe.Validate(); err != nil {
		return fmt.Errorf("invalid candidate metadata: %w", err)
	}
	if c.ChainID != strings.TrimSpace(c.ChainID) || c.ContractAddress != strings.TrimSpace(c.ContractAddress) {
		return errors.New("candidate chain id and contract address must be trimmed")
	}
	return nil
}

// ProviderMapping links one provider's external ID to a canonical asset.
type ProviderMapping struct {
	ProviderID string
	ExternalID string
	AssetID    string
}

// ResolutionDecision is an auditable, deterministic explanation. It proposes
// outcomes only; it never creates assets or mutates provider mappings.
type ResolutionDecision struct {
	ProviderID        string
	ExternalID        string
	Status            ResolutionStatus
	AssetID           string
	MatchedBy         string
	Reason            string
	RelatedExternalID string
}

type providerKey struct {
	providerID string
	externalID string
}

// ResolveCandidates evaluates a discovery batch against a catalog snapshot.
// Contract identity is authoritative; provider mappings are authoritative only
// within their provider namespace. Names and symbols are never matching keys.
func ResolveCandidates(candidates []Candidate, assets []Asset, mappings []ProviderMapping) ([]ResolutionDecision, error) {
	assetsByID := make(map[string]Asset, len(assets))
	assetsByContract := make(map[Identity][]string, len(assets))
	for i, canonical := range assets {
		if err := canonical.Validate(); err != nil {
			return nil, fmt.Errorf("catalog asset %d: %w", i, err)
		}
		if _, exists := assetsByID[canonical.ID]; exists {
			return nil, fmt.Errorf("catalog contains duplicate asset id %q", canonical.ID)
		}
		assetsByID[canonical.ID] = canonical
		if canonical.ChainID != "" {
			identity, err := ContractIdentity(canonical.ChainID, canonical.ContractAddress)
			if err != nil {
				return nil, fmt.Errorf("catalog asset %q identity: %w", canonical.ID, err)
			}
			assetsByContract[identity] = append(assetsByContract[identity], canonical.ID)
		}
	}

	mappingsByProviderKey := make(map[providerKey][]string, len(mappings))
	for i, mapping := range mappings {
		if strings.TrimSpace(mapping.ProviderID) == "" || mapping.ProviderID != strings.TrimSpace(mapping.ProviderID) ||
			strings.TrimSpace(mapping.ExternalID) == "" || mapping.ExternalID != strings.TrimSpace(mapping.ExternalID) ||
			strings.TrimSpace(mapping.AssetID) == "" || mapping.AssetID != strings.TrimSpace(mapping.AssetID) {
			return nil, fmt.Errorf("provider mapping %d has invalid identity fields", i)
		}
		if _, exists := assetsByID[mapping.AssetID]; !exists {
			return nil, fmt.Errorf("provider mapping %d references unknown asset %q", i, mapping.AssetID)
		}
		key := providerKey{providerID: mapping.ProviderID, externalID: mapping.ExternalID}
		mappingsByProviderKey[key] = append(mappingsByProviderKey[key], mapping.AssetID)
	}

	type prepared struct {
		candidate Candidate
		identity  *Identity
	}
	preparedCandidates := make([]prepared, len(candidates))
	contractGroups := make(map[Identity][]int)
	for i, candidate := range candidates {
		if err := candidate.Validate(); err != nil {
			return nil, fmt.Errorf("candidate %d: %w", i, err)
		}
		preparedCandidates[i].candidate = candidate
		if candidate.ChainID != "" {
			identity, err := ContractIdentity(candidate.ChainID, candidate.ContractAddress)
			if err != nil {
				return nil, fmt.Errorf("candidate %d identity: %w", i, err)
			}
			preparedCandidates[i].identity = &identity
			contractGroups[identity] = append(contractGroups[identity], i)
		}
	}

	primaryByContract := make(map[Identity]int, len(contractGroups))
	for identity, indices := range contractGroups {
		sort.Slice(indices, func(i, j int) bool {
			left, right := preparedCandidates[indices[i]].candidate, preparedCandidates[indices[j]].candidate
			if left.ProviderID == right.ProviderID {
				return left.ExternalID < right.ExternalID
			}
			return left.ProviderID < right.ProviderID
		})
		primaryByContract[identity] = indices[0]
	}

	decisions := make([]ResolutionDecision, len(candidates))
	for i, item := range preparedCandidates {
		candidate := item.candidate
		decision := ResolutionDecision{ProviderID: candidate.ProviderID, ExternalID: candidate.ExternalID}
		key := providerKey{providerID: candidate.ProviderID, externalID: candidate.ExternalID}
		mappedIDs := uniqueStrings(mappingsByProviderKey[key])
		if len(mappedIDs) > 1 {
			decision.Status = ResolutionAmbiguous
			decision.Reason = "provider external id maps to multiple canonical assets"
			decisions[i] = decision
			continue
		}

		if item.identity != nil {
			contractIDs := uniqueStrings(assetsByContract[*item.identity])
			if len(mappedIDs) == 1 && (len(contractIDs) == 0 || mappedIDs[0] != contractIDs[0]) {
				decision.Status = ResolutionConflict
				decision.AssetID = mappedIDs[0]
				decision.MatchedBy = "provider_mapping"
				decision.Reason = "provider mapping conflicts with the candidate's contract identity"
			} else if len(contractIDs) > 1 {
				decision.Status = ResolutionAmbiguous
				decision.Reason = "contract identity matches multiple canonical assets"
			} else if len(contractIDs) == 1 {
				decision.Status = ResolutionMatchedContract
				decision.AssetID = contractIDs[0]
				decision.MatchedBy = "chain_contract"
				decision.Reason = "chain and normalized contract address match exactly"
			} else if primaryByContract[*item.identity] != i {
				primary := preparedCandidates[primaryByContract[*item.identity]].candidate
				decision.Status = ResolutionDuplicate
				decision.RelatedExternalID = primary.ProviderID + ":" + primary.ExternalID
				decision.Reason = "same contract identity is already represented by another candidate in this batch"
			} else {
				decision.Status = ResolutionProposedNew
				decision.MatchedBy = "chain_contract"
				decision.Reason = "no canonical asset has this contract identity; creation requires a separate command"
			}
		} else if len(mappedIDs) == 1 {
			decision.Status = ResolutionMatchedProvider
			decision.AssetID = mappedIDs[0]
			decision.MatchedBy = "provider_mapping"
			decision.Reason = "provider-scoped external id has an existing canonical mapping"
		} else {
			decision.Status = ResolutionUnresolved
			decision.Reason = "candidate has no contract identity or existing provider mapping; manual resolution is required"
		}
		decisions[i] = decision
	}
	return decisions, nil
}

func uniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
