package uisrv

import (
	"crypto/sha256"
	"google.golang.org/protobuf/proto"
)

func packageMessageHash(msg proto.Message) ([]byte, error) {
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(msg)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}
