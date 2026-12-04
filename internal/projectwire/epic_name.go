package projectwire

const EpicChatNameVersion = "epic-chat-name/1"

type EpicChatName struct {
	SchemaVersion string `json:"schema_version"`
	AuthorityID   string `json:"authority_id"`
	Name          string `json:"name"`
}
