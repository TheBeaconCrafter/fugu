package models

import (
	"github.com/pufferpanel/pufferpanel/v3"
	"gopkg.in/go-playground/validator.v9"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NodeNicknameMaxLength is the maximum length of a node nickname in characters.
const NodeNicknameMaxLength = 100

// ValidateNickname checks a node nickname: at most 100 characters (after trimming surrounding whitespace),
// printable characters only. An empty nickname is valid and means "no nickname".
func ValidateNickname(nickname string) error {
	nickname = strings.TrimSpace(nickname)
	if !utf8.ValidString(nickname) {
		return pufferpanel.ErrFieldMustBePrintable("nickname")
	}
	if utf8.RuneCountInString(nickname) > NodeNicknameMaxLength {
		return pufferpanel.ErrFieldLength("nickname", 0, NodeNicknameMaxLength)
	}
	for _, r := range nickname {
		if !unicode.IsPrint(r) {
			return pufferpanel.ErrFieldMustBePrintable("nickname")
		}
	}
	return nil
}

type NodeView struct {
	Id          uint   `json:"id"`
	Name        string `json:"name,omitempty"`
	PublicHost  string `json:"publicHost,omitempty"`
	PrivateHost string `json:"privateHost,omitempty"`
	PublicPort  uint16 `json:"publicPort,omitempty"`
	PrivatePort uint16 `json:"privatePort,omitempty"`
	SFTPPort    uint16 `json:"sftpPort,omitempty"`
	Local       bool   `json:"isLocal"`
	//Nickname is an optional display name (Fugu addition). Always present in responses (empty when unset).
	//In requests, leave it out to keep the current value and send "" to clear it.
	Nickname *string `json:"nickname,omitempty"`
	//DisplayName is the nickname when set, else the name, else the public host (Fugu addition, read-only)
	DisplayName string `json:"displayName,omitempty"`
} //@name Node

type NodesView []*NodeView //@name Nodes

func FromNode(n *Node) *NodeView {
	nickname := n.Nickname
	return &NodeView{
		Id:          n.ID,
		Name:        n.Name,
		PublicHost:  n.PublicHost,
		PrivateHost: n.PrivateHost,
		PublicPort:  n.PublicPort,
		PrivatePort: n.PrivatePort,
		SFTPPort:    n.SFTPPort,
		Local:       n.IsLocal(),
		Nickname:    &nickname,
		DisplayName: n.DisplayName(),
	}
}

func FromNodes(n []*Node) *NodesView {
	result := make(NodesView, len(n))

	for k, v := range n {
		result[k] = FromNode(v)
	}

	return &result
}

func (n *NodeView) CopyToModel(newModel *Node) {
	if n.Name != "" {
		newModel.Name = n.Name
	}

	if n.PublicHost != "" {
		newModel.PublicHost = n.PublicHost
	}

	if n.PrivateHost != "" {
		newModel.PrivateHost = n.PrivateHost
	}

	if n.PublicPort > 0 {
		newModel.PublicPort = n.PublicPort
	}

	if n.PrivatePort > 0 {
		newModel.PrivatePort = n.PrivatePort
	}

	if n.SFTPPort > 0 {
		newModel.SFTPPort = n.SFTPPort
	}

	if n.Nickname != nil {
		newModel.Nickname = strings.TrimSpace(*n.Nickname)
	}
}

func (n *NodeView) Valid(allowEmpty bool) error {
	validate := validator.New()

	if !allowEmpty && validate.Var(n.Name, "required") != nil {
		return pufferpanel.ErrFieldRequired("name")
	}

	if validate.Var(n.Name, "omitempty,printascii") != nil {
		return pufferpanel.ErrFieldMustBePrintable("name")
	}

	if n.Nickname != nil {
		if err := ValidateNickname(*n.Nickname); err != nil {
			return err
		}
	}

	testName := url.QueryEscape(n.Name)
	if testName != n.Name {
		return pufferpanel.ErrFieldHasURICharacters("name")
	}

	if !allowEmpty && validate.Var(n.PublicHost, "required") != nil {
		return pufferpanel.ErrFieldMustBePrintable("publicHost")
	}

	if validate.Var(n.PublicHost, "omitempty,ip|fqdn") != nil {
		return pufferpanel.ErrFieldIsInvalidHost("publicHost")
	}

	if !allowEmpty && validate.Var(n.PrivateHost, "required") != nil {
		return pufferpanel.ErrFieldMustBePrintable("privateHost")
	}

	if validate.Var(n.PrivateHost, "omitempty,ip_addr|fqdn") != nil {
		return pufferpanel.ErrFieldIsInvalidHost("privateHost")
	}

	if allowEmpty {
		if validate.Var(n.PublicPort, "min=0,max=65535") != nil {
			return pufferpanel.ErrFieldTooLarge("publicPort", 65535)
		}

		if validate.Var(n.PrivatePort, "min=0,max=65535") != nil {
			return pufferpanel.ErrFieldTooLarge("privatePort", 65535)
		}

		if validate.Var(n.SFTPPort, "min=0,max=65535") != nil {
			return pufferpanel.ErrFieldTooLarge("sftpPort", 65535)
		}
	} else {
		if validate.Var(n.PublicPort, "min=1,max=65535") != nil {
			return pufferpanel.ErrFieldNotBetween("publicPort", 1, 65535)
		}

		if validate.Var(n.PrivatePort, "min=1,max=65535") != nil {
			return pufferpanel.ErrFieldNotBetween("privatePort", 1, 65535)
		}

		if validate.Var(n.SFTPPort, "min=1,max=65535") != nil {
			return pufferpanel.ErrFieldNotBetween("sftpPort", 1, 65535)
		}
	}

	if n.SFTPPort != 0 && n.SFTPPort == n.PublicPort {
		return pufferpanel.ErrFieldEqual("sftpPort", "publicPort")
	}

	if n.SFTPPort != 0 && n.SFTPPort == n.PrivatePort {
		return pufferpanel.ErrFieldEqual("sftpPort", "privatePort")
	}

	return nil
}
