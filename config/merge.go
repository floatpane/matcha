package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// jsonObject is a JSON object that keeps the order of its keys and the ones
// this version does not know.
type jsonObject struct {
	keys   []string
	values map[string]json.RawMessage
}

func (o *jsonObject) set(key string, value json.RawMessage) {
	if o.values == nil {
		o.values = make(map[string]json.RawMessage)
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *jsonObject) UnmarshalJSON(data []byte) error {
	*o = jsonObject{}
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return errors.New("not a JSON object")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		o.set(key.(string), value)
	}
	return nil
}

func (o jsonObject) MarshalJSON() ([]byte, error) {
	out := []byte{'{'}
	for i, key := range o.keys {
		if i > 0 {
			out = append(out, ',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		out = append(append(append(out, name...), ':'), o.values[key]...)
	}
	return append(out, '}'), nil
}

// mergeConfig returns theirs, the config file as it is now, with the changes
// that lead from base to ours. Another Matcha, or the user with an editor, may
// have changed the file since base was read from it or written to it.
func mergeConfig(base, ours, theirs []byte) ([]byte, error) {
	var b, o, t jsonObject
	for i, object := range []*jsonObject{&b, &o, &t} {
		if err := json.Unmarshal([][]byte{base, ours, theirs}[i], object); err != nil {
			return nil, err
		}
	}
	merged := mergeObjects(b, o, t)
	accounts, err := mergeAccounts(b.values["accounts"], o.values["accounts"], t.values["accounts"])
	if err != nil {
		return nil, err
	}
	merged.set("accounts", accounts)
	return json.MarshalIndent(merged, "", "  ")
}

func mergeObjects(base, ours, theirs jsonObject) jsonObject {
	var merged jsonObject
	for _, key := range slices.Concat(ours.keys, theirs.keys) {
		value := theirs.values[key]
		if !bytes.Equal(ours.values[key], base.values[key]) {
			value = ours.values[key]
		}
		if value != nil {
			merged.set(key, value)
		}
	}
	return merged
}

// mergeAccounts is mergeConfig for the list of accounts, which are told apart
// by their ID.
func mergeAccounts(base, ours, theirs json.RawMessage) (json.RawMessage, error) {
	parse := func(data json.RawMessage) (ids []string, accounts map[string]jsonObject, err error) {
		var list []jsonObject
		if data != nil {
			err = json.Unmarshal(data, &list)
		}
		accounts = make(map[string]jsonObject, len(list))
		for _, account := range list {
			id := string(account.values["id"])
			ids = append(ids, id)
			accounts[id] = account
		}
		return ids, accounts, err
	}
	_, b, err := parse(base)
	if err != nil {
		return nil, err
	}
	ourIDs, o, err := parse(ours)
	if err != nil {
		return nil, err
	}
	theirIDs, t, err := parse(theirs)
	if err != nil {
		return nil, err
	}

	merged := []jsonObject{}
	for _, id := range ourIDs {
		_, inBase := b[id]
		there, inTheirs := t[id]
		if inTheirs {
			merged = append(merged, mergeObjects(b[id], o[id], there))
		} else if !inBase { // otherwise it was removed there
			merged = append(merged, o[id])
		}
	}
	for _, id := range theirIDs {
		_, inBase := b[id]
		if _, inOurs := o[id]; !inOurs && !inBase { // otherwise it was removed here
			merged = append(merged, t[id])
		}
	}
	return json.Marshal(merged)
}
