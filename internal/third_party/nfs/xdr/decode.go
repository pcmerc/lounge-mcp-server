// Copyright © 2017 VMware, Inc. All Rights Reserved.
// SPDX-License-Identifier: BSD-2-Clause
package xdr

import (
	"errors"
	"io"

	xdr "mcpserver/internal/third_party/xdr2"
)

func Read(r io.Reader, val interface{}) error {
	_, err := xdr.Unmarshal(r, val)
	return err
}

func ReadUint32(r io.Reader) (uint32, error) {
	var n uint32
	if err := Read(r, &n); err != nil {
		return n, err
	}

	return n, nil
}

func ReadOpaque(r io.Reader) ([]byte, error) {
	length, err := ReadUint32(r)
	if err != nil {
		return nil, err
	}

	if tooLong(r, uint64(length)) {
		return nil, errTooLong
	}
	buf := make([]byte, length)
	if _, err = r.Read(buf); err != nil {
		return nil, err
	}

	return buf, nil
}

func ReadUint32List(r io.Reader) ([]uint32, error) {
	length, err := ReadUint32(r)
	if err != nil {
		return nil, err
	}

	if tooLong(r, uint64(length)*4) {
		return nil, errTooLong
	}
	buf := make([]uint32, length)

	for i := 0; i < int(length); i++ {
		buf[i], err = ReadUint32(r)
		if err != nil {
			return nil, err
		}
	}

	return buf, nil
}

// Lounge: a length longer than what's left of the reply is refused before
// anything is allocated for it.
var errTooLong = errors.New("xdr: length beyond the end of the reply")

func tooLong(r io.Reader, n uint64) bool {
	if l, ok := r.(interface{ Len() int }); ok {
		return n > uint64(l.Len())
	}
	return false
}
