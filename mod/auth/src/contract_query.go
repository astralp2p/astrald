package auth

import (
	"fmt"
	authmod "github.com/astralp2p/astrald/mod/auth"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

type contractQuery struct {
	*DB
	log     *log.Logger
	issuer  *astral.Identity
	subject *astral.Identity
	actions []string
}

func (q *contractQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	q.issuer = id
	return q
}

func (q *contractQuery) WithSubject(id *astral.Identity) authmod.ContractQueryBuilder {
	q.subject = id
	return q
}

func (q *contractQuery) WithAction(actions ...astral.Object) authmod.ContractQueryBuilder {
	for _, a := range actions {
		q.actions = append(q.actions, a.ObjectType())
	}

	return q
}

func (q *contractQuery) Find(ctx *astral.Context) ([]*authapi.SignedContract, error) {
	rows, err := q.DB.findActiveContracts(q)
	if err != nil {
		return nil, err
	}

	var result []*authapi.SignedContract
	for _, row := range rows {
		dbClauses, err := q.DB.findContractClauses(row.ObjectID)
		if err != nil {
			return nil, err
		}

		sc, err := toSignedContract(row, dbClauses)
		if err != nil {
			q.log.Error("contract %v skipped: %v", row.ObjectID, err)
			continue
		}
		// why: a contract indexed before the clause rule grants nothing.
		if err = validateClauses(sc); err != nil {
			q.log.Logv(1, "contract %v skipped: %v", row.ObjectID, err)
			continue
		}
		result = append(result, sc)
	}

	return result, nil
}

// toSignedContract rebuilds the signed contract that row and its permit rows index.
// note: a contract field the row drops changes the rebuilt object ID, and
// VerifyContract then fails on both signatures.
func toSignedContract(row *dbContract, dbClauses []*dbContractClause) (*authapi.SignedContract, error) {
	var clauses []*authapi.Clause
	for _, row := range dbClauses {
		clause, err := astral.DecodeAs[*authapi.Clause](row.Data)
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, clause)
	}

	issuerSig, err := astral.DecodeAs[*crypto.Signature](row.IssuerSig)
	if err != nil {
		return nil, fmt.Errorf("decode issuer signature: %w", err)
	}

	subjectSig, err := astral.DecodeAs[*crypto.Signature](row.SubjectSig)
	if err != nil {
		return nil, fmt.Errorf("decode subject signature: %w", err)
	}

	return &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    row.IssuerID,
			Subject:   row.SubjectID,
			ExpiresAt: astral.Time(row.ExpiresAt),
			Clauses:   clauses,
			RequestID: row.RequestID,
		},
		IssuerSig:  issuerSig,
		SubjectSig: subjectSig,
	}, nil
}
