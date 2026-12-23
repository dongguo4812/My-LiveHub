package kuaishou

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"strconv"
	"strings"
	"time"

	eventstream "github.com/dongguo4812/My-LiveHub/app/internal/events"
)

const (
	kuaishouPayloadTypeFeedPush = 310
	kuaishouCompressionNone     = 0
	kuaishouCompressionGZIP     = 2
	kuaishouCompressionAES      = 3
)

type protoField struct {
	number   int
	wireType int
	value    uint64
	bytes    []byte
}

func decodeKuaishouSocketFrame(frame []byte, roomID string) ([]eventstream.Event, error) {
	fields, err := parseProtoFields(frame)
	if err != nil {
		return nil, fmt.Errorf("decode Kuaishou SocketMessage: %w", err)
	}

	var payloadType, compression uint64
	var payload []byte
	for _, field := range fields {
		switch field.number {
		case 1:
			payloadType = field.value
		case 2:
			compression = field.value
		case 3:
			payload = field.bytes
		}
	}
	if payloadType != kuaishouPayloadTypeFeedPush || len(payload) == 0 {
		return nil, nil
	}

	switch compression {
	case kuaishouCompressionNone, 1:
	case kuaishouCompressionGZIP:
		reader, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("open Kuaishou gzip feed: %w", err)
		}
		decompressed, readErr := io.ReadAll(io.LimitReader(reader, 8<<20))
		closeErr := reader.Close()
		if readErr != nil {
			return nil, fmt.Errorf("decompress Kuaishou feed: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close Kuaishou gzip feed: %w", closeErr)
		}
		payload = decompressed
	case kuaishouCompressionAES:
		return nil, errors.New("Kuaishou feed uses unsupported AES compression")
	default:
		// Current public web clients treat unknown compression values as raw
		// protobuf payloads. Keep that forward-compatible behavior.
	}

	return decodeKuaishouFeedPush(payload, roomID)
}

func decodeKuaishouFeedPush(payload []byte, roomID string) ([]eventstream.Event, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return nil, fmt.Errorf("decode Kuaishou SCWebFeedPush: %w", err)
	}

	roomNumber, _ := strconv.Atoi(roomID)
	result := make([]eventstream.Event, 0)
	for _, field := range fields {
		switch field.number {
		case 5: // commentFeeds
			if field.wireType != 2 {
				continue
			}
			event, ok, err := decodeKuaishouComment(field.bytes, roomNumber)
			if err == nil && ok {
				result = append(result, event)
			}
		case 8: // likeFeeds
			if field.wireType != 2 {
				continue
			}
			event, ok, err := decodeKuaishouLike(field.bytes, roomNumber)
			if err == nil && ok {
				result = append(result, event)
			}
		case 9: // giftFeeds
			if field.wireType != 2 {
				continue
			}
			event, ok, err := decodeKuaishouGift(field.bytes, roomNumber)
			if err == nil && ok {
				result = append(result, event)
			}
		case 11: // systemNoticeFeeds
			if field.wireType != 2 {
				continue
			}
			event, ok, err := decodeKuaishouSystemNotice(field.bytes, roomNumber)
			if err == nil && ok {
				result = append(result, event)
			}
		case 12: // shareFeeds
			if field.wireType != 2 {
				continue
			}
			event, ok, err := decodeKuaishouShare(field.bytes, roomNumber)
			if err == nil && ok {
				result = append(result, event)
			}
		}
	}
	return result, nil
}

func decodeKuaishouComment(payload []byte, roomID int) (eventstream.Event, bool, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return eventstream.Event{}, false, err
	}
	var user kuaishouUser
	var content, color string
	var timestamp uint64
	var audienceState kuaishouAudienceState
	for _, field := range fields {
		switch field.number {
		case 2:
			if field.wireType == 2 {
				user, err = decodeKuaishouUser(field.bytes)
				if err != nil {
					return eventstream.Event{}, false, err
				}
			}
		case 3:
			content = protoString(field)
		case 6:
			color = protoString(field)
		case 8:
			if field.wireType == 2 { audienceState, err = decodeKuaishouAudienceState(field.bytes); if err != nil { return eventstream.Event{}, false, err } }
		case 9:
			timestamp = field.value
		}
	}
	content = strings.TrimSpace(content)
	if content == "" || strings.TrimSpace(user.name) == "" {
		return eventstream.Event{}, false, nil
	}
	return eventstream.Event{
		PlatformID: "kuaishou",
		Source: "live",
		Type: "danmaku",
		RoomID: roomID,
		UserID: user.numericID(),
		PlatformUserID: user.principalID,
		UserName: user.name,
		Avatar: user.avatar,
		IsModerator: audienceState.assistantType == 1 || audienceState.assistantType == 2,
		FanMedalLevel: audienceState.fanGroupLevel,
		Content: content,
		Color: parseKuaishouColor(color),
		Timestamp: normalizeKuaishouTimestamp(timestamp),
	}, true, nil
}


type kuaishouAudienceState struct {
	assistantType int
	fanGroupLevel int
}

// LiveAudienceState is WebCommentFeed.senderState (field 8). Its schema is
// documented by the platform's protobuf definition: assistantType=3,
// fansGroupIntimacyLevel=4, liveFansGroupState=6.
func decodeKuaishouAudienceState(payload []byte) (kuaishouAudienceState, error) {
	fields, err := parseProtoFields(payload)
	if err != nil { return kuaishouAudienceState{}, err }
	var state kuaishouAudienceState
	for _, field := range fields {
		switch field.number {
		case 3: // AssistantType: SUPER=1, JUNIOR=2
			if field.wireType == 0 { state.assistantType = int(field.value) }
		case 4: // fansGroupIntimacyLevel
			if field.wireType == 0 && field.value <= uint64(^uint(0)>>1) { state.fanGroupLevel = int(field.value) }
		case 6: // LiveFansGroupState.intimacyLevel
			if field.wireType != 2 { continue }
			nested, nestedErr := parseProtoFields(field.bytes)
			if nestedErr != nil { return kuaishouAudienceState{}, nestedErr }
			for _, value := range nested {
				if value.number == 1 && value.wireType == 0 && value.value <= uint64(^uint(0)>>1) && value.value > uint64(state.fanGroupLevel) {
					state.fanGroupLevel = int(value.value)
				}
			}
		}
	}
	return state, nil
}

func decodeKuaishouLike(payload []byte, roomID int) (eventstream.Event, bool, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return eventstream.Event{}, false, err
	}
	var user kuaishouUser
	for _, field := range fields {
		if field.number == 2 && field.wireType == 2 {
			user, err = decodeKuaishouUser(field.bytes)
			if err != nil {
				return eventstream.Event{}, false, err
			}
		}
	}
	if strings.TrimSpace(user.name) == "" {
		return eventstream.Event{}, false, nil
	}
	return eventstream.Event{
		PlatformID: "kuaishou",
		Source: "live",
		Type: "like",
		RoomID: roomID,
		UserID: user.numericID(),
		PlatformUserID: user.principalID,
		UserName: user.name,
		Avatar: user.avatar,
		Content: "为直播间点赞",
		LikeCount: 1,
		Timestamp: time.Now().UnixMilli(),
	}, true, nil
}

func decodeKuaishouGift(payload []byte, roomID int) (eventstream.Event, bool, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return eventstream.Event{}, false, err
	}
	var user kuaishouUser
	var giftID, count uint64
	var timestamp uint64
	for _, field := range fields {
		switch field.number {
		case 2:
			if field.wireType == 2 {
				user, err = decodeKuaishouUser(field.bytes)
				if err != nil {
					return eventstream.Event{}, false, err
				}
			}
		case 3:
			timestamp = field.value
		case 4:
			giftID = field.value
		case 7:
			if count == 0 {
				count = field.value
			}
		case 8:
			if field.value > 0 {
				count = field.value
			}
		}
	}
	if strings.TrimSpace(user.name) == "" || giftID == 0 || giftID > uint64(^uint(0)>>1) {
		return eventstream.Event{}, false, nil
	}
	if count > uint64(^uint(0)>>1) {
		count = uint64(^uint(0) >> 1)
	}
	if count == 0 {
		count = 1
	}
	giftName := fmt.Sprintf("礼物 #%d", giftID)
	return eventstream.Event{
		PlatformID: "kuaishou",
		Source: "live",
		Type: "gift",
		RoomID: roomID,
		UserID: user.numericID(),
		PlatformUserID: user.principalID,
		UserName: user.name,
		Avatar: user.avatar,
		Content: fmt.Sprintf("赠送了 %s × %d", giftName, count),
		GiftID: int(giftID),
		GiftResourceID: strconv.FormatUint(giftID, 10),
		GiftName: giftName,
		GiftCount: int(count),
		UnitPrice: -1, // The live feed carries an ID/count, not a verified price.
		Timestamp: normalizeKuaishouTimestamp(timestamp),
	}, true, nil
}

func decodeKuaishouShare(payload []byte, roomID int) (eventstream.Event, bool, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return eventstream.Event{}, false, err
	}
	var user kuaishouUser
	var timestamp uint64
	for _, field := range fields {
		switch field.number {
		case 2:
			if field.wireType == 2 {
				user, err = decodeKuaishouUser(field.bytes)
				if err != nil {
					return eventstream.Event{}, false, err
				}
			}
		case 3:
			timestamp = field.value
		}
	}
	if strings.TrimSpace(user.name) == "" {
		return eventstream.Event{}, false, nil
	}
	return eventstream.Event{
		PlatformID: "kuaishou",
		Source: "live",
		Type: "share",
		RoomID: roomID,
		UserID: user.numericID(),
		PlatformUserID: user.principalID,
		UserName: user.name,
		Avatar: user.avatar,
		Content: "分享了直播间",
		Timestamp: normalizeKuaishouTimestamp(timestamp),
	}, true, nil
}

func decodeKuaishouSystemNotice(payload []byte, roomID int) (eventstream.Event, bool, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return eventstream.Event{}, false, err
	}
	var user kuaishouUser
	var content string
	var timestamp uint64
	for _, field := range fields {
		switch field.number {
		case 2:
			if field.wireType == 2 {
				user, err = decodeKuaishouUser(field.bytes)
				if err != nil {
					return eventstream.Event{}, false, err
				}
			}
		case 3:
			timestamp = field.value
		case 4:
			content = protoString(field)
		}
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return eventstream.Event{}, false, nil
	}
	eventType := ""
	switch {
	case strings.Contains(content, "关注"):
		eventType = "follow"
	case strings.Contains(content, "进入") && strings.Contains(content, "直播间"):
		eventType = "welcome"
	default:
		return eventstream.Event{}, false, nil
	}
	name := strings.TrimSpace(user.name)
	if name == "" {
		return eventstream.Event{}, false, nil
	}
	return eventstream.Event{
		PlatformID: "kuaishou",
		Source: "live",
		Type: eventType,
		RoomID: roomID,
		UserID: user.numericID(),
		PlatformUserID: user.principalID,
		UserName: name,
		Avatar: user.avatar,
		Content: content,
		Timestamp: normalizeKuaishouTimestamp(timestamp),
	}, true, nil
}

type kuaishouUser struct {
	principalID string
	name        string
	avatar      string
}

func decodeKuaishouUser(payload []byte) (kuaishouUser, error) {
	fields, err := parseProtoFields(payload)
	if err != nil {
		return kuaishouUser{}, err
	}
	var user kuaishouUser
	for _, field := range fields {
		switch field.number {
		case 1:
			user.principalID = protoString(field)
		case 2:
			user.name = protoString(field)
		case 3:
			user.avatar = protoString(field)
		}
	}
	return user, nil
}

func (u kuaishouUser) numericID() int {
	if id, err := strconv.ParseInt(u.principalID, 10, 64); err == nil && id > 0 {
		return int(id)
	}
	if u.principalID == "" {
		return 0
	}
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(u.principalID))
	return int(hash.Sum64() & uint64(^uint(0)>>1))
}

func parseKuaishouFields(data []byte) ([]protoField, error) {
	return parseProtoFields(data)
}

func parseProtoFields(data []byte) ([]protoField, error) {
	fields := make([]protoField, 0)
	for offset := 0; offset < len(data); {
		key, next, err := readProtoVarint(data, offset)
		if err != nil {
			return nil, err
		}
		offset = next
		number := int(key >> 3)
		wireType := int(key & 7)
		if number <= 0 {
			return nil, errors.New("invalid protobuf field number")
		}
		field := protoField{number: number, wireType: wireType}
		switch wireType {
		case 0:
			field.value, offset, err = readProtoVarint(data, offset)
			if err != nil {
				return nil, err
			}
		case 1:
			if len(data)-offset < 8 {
				return nil, io.ErrUnexpectedEOF
			}
			offset += 8
		case 2:
			length, nextOffset, readErr := readProtoVarint(data, offset)
			if readErr != nil {
				return nil, readErr
			}
			offset = nextOffset
			if length > uint64(len(data)-offset) {
				return nil, io.ErrUnexpectedEOF
			}
			field.bytes = data[offset : offset+int(length)]
			offset += int(length)
		case 5:
			if len(data)-offset < 4 {
				return nil, io.ErrUnexpectedEOF
			}
			offset += 4
		default:
			return nil, fmt.Errorf("unsupported protobuf wire type %d", wireType)
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func readProtoVarint(data []byte, offset int) (uint64, int, error) {
	var value uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if offset >= len(data) {
			return 0, offset, io.ErrUnexpectedEOF
		}
		b := data[offset]
		offset++
		if shift == 63 && b > 1 {
			return 0, offset, errors.New("protobuf varint exceeds 64 bits")
		}
		value |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return value, offset, nil
		}
	}
	return 0, offset, errors.New("protobuf varint exceeds 64 bits")
}

func protoString(field protoField) string {
	if field.wireType != 2 {
		return ""
	}
	return string(field.bytes)
}

func normalizeKuaishouTimestamp(value uint64) int64 {
	if value == 0 {
		return time.Now().UnixMilli()
	}
	if value < 1_000_000_000_000 {
		if value > uint64(^uint64(0)>>1)/1000 {
			return time.Now().UnixMilli()
		}
		value *= 1000
	}
	if value > uint64(^uint64(0)>>1) {
		return time.Now().UnixMilli()
	}
	return int64(value)
}

func parseKuaishouColor(value string) uint32 {
	value = strings.TrimSpace(strings.TrimPrefix(value, "#"))
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return 0
	}
	return uint32(parsed)
}
