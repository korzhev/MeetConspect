package handler

import "encoding/binary"

func completeWAV(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	if riffSize < 4 || uint64(riffSize) > uint64(len(data)-8) {
		return false
	}

	var hasFormat, hasSamples bool
	for chunks := data[12 : 8+int(riffSize)]; len(chunks) != 0; {
		name, payload, rest, ok := nextWAVChunk(chunks)
		if !ok {
			return false
		}
		switch name {
		case "fmt ":
			if !completeWAVFormat(payload) {
				return false
			}
			hasFormat = true
		case "data":
			if !hasFormat {
				return false
			}
			hasSamples = hasSamples || len(payload) > 0
		case "LIST":
			if len(payload) < 4 {
				return false
			}
			if string(payload[:4]) == "wavl" {
				if !hasFormat || !completeWAVSampleList(payload[4:]) {
					return false
				}
				hasSamples = true
			}
		}
		chunks = rest
	}
	return hasFormat && hasSamples
}

func completeWAVFormat(data []byte) bool {
	const pcmFormatSize = 16
	const extendedFormatSize = 18
	if len(data) == pcmFormatSize {
		return true
	}
	return len(data) >= extendedFormatSize &&
		int(binary.LittleEndian.Uint16(data[pcmFormatSize:extendedFormatSize])) <= len(data)-extendedFormatSize
}

func completeWAVSampleList(chunks []byte) bool {
	hasSamples := false
	for len(chunks) != 0 {
		name, payload, rest, ok := nextWAVChunk(chunks)
		if !ok {
			return false
		}
		switch name {
		case "data":
			hasSamples = hasSamples || len(payload) > 0
		case "slnt":
			if len(payload) != 4 {
				return false
			}
			hasSamples = hasSamples || binary.LittleEndian.Uint32(payload) > 0
		}
		chunks = rest
	}
	return hasSamples
}

func nextWAVChunk(data []byte) (name string, payload, rest []byte, ok bool) {
	const headerSize = 8
	if len(data) < headerSize {
		return "", nil, nil, false
	}
	size := binary.LittleEndian.Uint32(data[4:headerSize])
	if uint64(size) > uint64(len(data)-headerSize) {
		return "", nil, nil, false
	}
	end := headerSize + int(size)
	next := end
	// The next chunk starts on an even byte boundary. Some writers omit the final pad.
	if size%2 != 0 && end < len(data) {
		next++
	}
	return string(data[:4]), data[headerSize:end], data[next:], true
}
