package auth

import (
	"bytes"
	"fmt"
	authmod "github.com/astralp2p/astrald/mod/auth"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

type dbContractClause struct {
	ID       uint             `gorm:"primaryKey;autoIncrement"`
	ObjectID *astral.ObjectID `gorm:"index"`
	Name     string           `gorm:"index"`
	Data     []byte
}

func (dbContractClause) TableName() string { return authmod.DBPrefix + "contract_permits" }

func toClause(row *dbContractClause) (*authapi.Clause, error) {
	return astral.DecodeAs[*authapi.Clause](row.Data)
}

func fromClause(objectID *astral.ObjectID, p *authapi.Clause) (*dbContractClause, error) {
	var buf bytes.Buffer
	_, err := astral.Encode(&buf, p)
	if err != nil {
		return nil, fmt.Errorf("encode permit: %w", err)
	}
	return &dbContractClause{ObjectID: objectID, Name: string(p.Type), Data: buf.Bytes()}, nil
}
