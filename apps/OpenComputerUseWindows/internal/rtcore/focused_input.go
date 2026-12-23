package rtcore

// ParseFocusedInputAction parses and validates one opt-in protocol v2 focused
// keyboard action line. It accepts only these exact wire shapes:
//
//	{"type":"press_key","target":{"kind":"focused","snapshotId":"..."},"params":{"key":"..."}}
//	{"type":"type_text","target":{"kind":"focused","snapshotId":"..."},"params":{"text":"..."}}
//
// Params use the standard press_key/type_text validation (optional
// "method":"auto", NFC normalization, length and chord checks). It is separate
// from ParseActionObject so v0.1 action parsing keeps its exact accepted
// inputs.
func ParseFocusedInputAction(line []byte) (ParsedAction, *ActionParseError) {
	obj, err := decodeStrictJSONObject(line)
	if err != nil {
		return ParsedAction{}, invalidAction("", err.Error())
	}
	if field, found := findGlobalMethodField(obj, ""); found {
		return ParsedAction{}, &ActionParseError{
			OcuCode: OcuCodeGlobalInputDisabled,
			Field:   field,
			Reason:  "global_input_disabled",
		}
	}
	if perr := checkAllowedKeys(obj, map[string]struct{}{
		"type":   {},
		"target": {},
		"params": {},
	}, ""); perr != nil {
		return ParsedAction{}, perr
	}

	rawType, ok := obj["type"]
	if !ok {
		return ParsedAction{}, invalidAction("type", "missing_field")
	}
	actionType, ok := rawType.(string)
	if !ok {
		return ParsedAction{}, invalidAction("type", "expected_string")
	}
	switch actionType {
	case "press_key", "type_text":
	default:
		return ParsedAction{}, invalidAction("type", "unsupported_type")
	}

	rawTarget, exists := obj["target"]
	if !exists {
		return ParsedAction{}, invalidAction("target", "missing_field")
	}
	normalizedTarget, perr := parseFocusedTarget(rawTarget)
	if perr != nil {
		return ParsedAction{}, perr
	}

	rawParams, exists := obj["params"]
	if !exists {
		return ParsedAction{}, invalidAction("params", "missing_field")
	}
	normalizedParams, perr := parseActionParams(actionType, rawParams, "focused")
	if perr != nil {
		return ParsedAction{}, perr
	}

	canonical := map[string]any{
		"type":   actionType,
		"target": normalizedTarget,
		"params": normalizedParams,
	}
	return ParsedAction{
		Type:            actionType,
		Target:          normalizedTarget,
		Params:          normalizedParams,
		CanonicalAction: canonical,
	}, nil
}

func parseFocusedTarget(value any) (map[string]any, *ActionParseError) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, invalidAction("target", "expected_object")
	}
	rawKind, ok := m["kind"]
	if !ok {
		return nil, invalidAction("target.kind", "missing_field")
	}
	kind, ok := rawKind.(string)
	if !ok {
		return nil, invalidAction("target.kind", "expected_string")
	}
	if kind != "focused" {
		return nil, invalidAction("target.kind", "unsupported_kind")
	}
	if perr := checkAllowedKeys(m, map[string]struct{}{
		"kind":       {},
		"snapshotId": {},
	}, "target"); perr != nil {
		return nil, perr
	}
	snapshotID, perr := parseSnapshotID(m)
	if perr != nil {
		return nil, perr
	}
	return map[string]any{
		"kind":       "focused",
		"snapshotId": snapshotID,
	}, nil
}
