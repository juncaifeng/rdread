package reddit

import (
	"encoding/json"
	"fmt"
	"io"
)

// Post 是列表接口返回的帖子。
type Post struct {
	ID          string
	Name        string // fullname，如 t3_abc123，用于分页游标
	Subreddit   string
	Author      string
	Title       string
	SelfText    string
	URL         string
	Permalink   string
	Domain      string
	Flair       string
	IsSelf      bool
	Over18      bool
	Stickied    bool
	Score       int
	NumComments int
	CreatedUTC  int64
}

// Listing 是一页列表结果。
type Listing struct {
	After  string
	Before string
	Posts  []Post
}

// Me 是当前授权账号信息。
type Me struct {
	Name         string `json:"name"`
	ID           string `json:"id"`
	LinkKarma    int    `json:"link_karma"`
	CommentKarma int    `json:"comment_karma"`
}

type listingJSON struct {
	Data struct {
		After    string      `json:"after"`
		Before   string      `json:"before"`
		Children []childJSON `json:"children"`
	} `json:"data"`
}

type childJSON struct {
	Kind string   `json:"kind"`
	Data postJSON `json:"data"`
}

type postJSON struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Subreddit   string  `json:"subreddit"`
	Author      string  `json:"author"`
	Title       string  `json:"title"`
	SelfText    string  `json:"selftext"`
	URL         string  `json:"url"`
	Permalink   string  `json:"permalink"`
	Domain      string  `json:"domain"`
	LinkFlair   string  `json:"link_flair_text"`
	IsSelf      bool    `json:"is_self"`
	Over18      bool    `json:"over_18"`
	Stickied    bool    `json:"stickied"`
	Score       int     `json:"score"`
	NumComments int     `json:"num_comments"`
	CreatedUTC  float64 `json:"created_utc"`
}

// decodeListing 解析列表响应。独立出来便于用离线 fixture 做单测。
func decodeListing(r io.Reader) (*Listing, error) {
	var raw listingJSON
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("解析列表响应: %w", err)
	}

	out := &Listing{After: raw.Data.After, Before: raw.Data.Before}
	for _, child := range raw.Data.Children {
		// 列表里可能混入 t1（评论）或 more 节点，只取 t3。
		if child.Kind != "t3" {
			continue
		}
		d := child.Data
		out.Posts = append(out.Posts, Post{
			ID:          d.ID,
			Name:        d.Name,
			Subreddit:   d.Subreddit,
			Author:      d.Author,
			Title:       d.Title,
			SelfText:    d.SelfText,
			URL:         d.URL,
			Permalink:   d.Permalink,
			Domain:      d.Domain,
			Flair:       d.LinkFlair,
			IsSelf:      d.IsSelf,
			Over18:      d.Over18,
			Stickied:    d.Stickied,
			Score:       d.Score,
			NumComments: d.NumComments,
			CreatedUTC:  int64(d.CreatedUTC),
		})
	}
	return out, nil
}
