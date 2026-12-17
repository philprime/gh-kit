package pr

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	feedbackReviewBot = regexp.MustCompile(`(?i)^(warden|cursor|bugbot|seer|copilot|codex|codeql)`)
	feedbackInfoBot   = regexp.MustCompile(`(?i)^(codecov|dependabot|renovate|github-actions|mergify|semantic-release|sonarcloud|snyk)|bot$|\[bot\]$`)
	feedbackHigh      = regexp.MustCompile(`(?i)^\s*(h:|h\s*:|high:|\[h\])|must\s+(fix|change|update|address)|this\s+(is\s+)?(wrong|incorrect|broken|buggy)|security\s+(issue|vulnerability|concern)|will\s+(break|cause|fail)|critical|blocker`)
	feedbackLow       = regexp.MustCompile(`(?i)^\s*(l:|l\s*:|low:|\[l\])|nit[:\s]|nitpick|suggestion[:\s]|consider\s+|could\s+(also\s+)?|might\s+(want\s+to|be\s+better)|optional[:\s]|minor[:\s]|style[:\s]|prefer\s+|what\s+do\s+you\s+think|up\s+to\s+you|take\s+it\s+or\s+leave|fwiw`)
)

type feedbackPRInfo struct {
	Number         int    `json:"number"`
	URL            string `json:"url"`
	Body           string `json:"body"`
	Author         string `json:"author"`
	ReviewDecision string `json:"review_decision"`
}

type feedbackReviewSummary struct {
	Author string `json:"author"`
	State  string `json:"state"`
	Body   string `json:"body"`
}

type feedbackSummary struct {
	High              int `json:"high"`
	Medium            int `json:"medium"`
	Low               int `json:"low"`
	BotComments       int `json:"bot_comments"`
	Resolved          int `json:"resolved"`
	ReviewBotFeedback int `json:"review_bot_feedback"`
	NeedsAttention    int `json:"needs_attention"`
}

type feedbackSnapshot struct {
	PR              feedbackPRInfo            `json:"pr"`
	ReviewSummaries []feedbackReviewSummary   `json:"review_summaries"`
	Summary         feedbackSummary           `json:"summary"`
	Feedback        map[string][]feedbackItem `json:"feedback"`
	ActionRequired  *string                   `json:"action_required"`
}

type feedbackItem struct {
	Author       string `json:"author"`
	Body         string `json:"body"`
	FullBody     string `json:"full_body"`
	SelfAuthored bool   `json:"self_authored,omitempty"`
	Type         string `json:"type,omitempty"`
	URL          string `json:"url,omitempty"`
	ReviewBot    bool   `json:"review_bot,omitempty"`
	*feedbackThreadContext
}

type feedbackThreadContext struct {
	ThreadID string          `json:"thread_id"`
	Path     string          `json:"path,omitempty"`
	Line     *int            `json:"line,omitempty"`
	Resolved bool            `json:"resolved,omitempty"`
	Outdated bool            `json:"outdated,omitempty"`
	Replies  []feedbackReply `json:"replies"`
}

type feedbackReply struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	URL    string `json:"url"`
}

func (p *feedbackPullRequest) snapshot() feedbackSnapshot {
	snapshot := feedbackSnapshot{
		PR: feedbackPRInfo{
			Number: p.Number, URL: p.URL, Body: p.Body, Author: p.Author.Login, ReviewDecision: p.ReviewDecision,
		},
		ReviewSummaries: []feedbackReviewSummary{},
		Feedback: map[string][]feedbackItem{
			"high": {}, "medium": {}, "low": {}, "bot": {}, "resolved": {},
		},
	}
	add := func(category string, item feedbackItem) {
		snapshot.Feedback[category] = append(snapshot.Feedback[category], item)
		if item.ReviewBot && (category == "high" || category == "medium" || category == "low") {
			snapshot.Summary.ReviewBotFeedback++
		}
	}
	for _, review := range p.Reviews.Nodes {
		if review.Body == "" {
			continue
		}
		author := review.Author.Login
		snapshot.ReviewSummaries = append(snapshot.ReviewSummaries, feedbackReviewSummary{Author: author, State: review.State, Body: review.Body})
		if review.State == "CHANGES_REQUESTED" && author != p.Author.Login {
			item := newFeedbackItem(author, review.Body, p.Author.Login)
			item.Type = "changes_requested"
			add("high", item)
		}
	}
	for _, thread := range p.ReviewThreads.Nodes {
		comments := thread.Comments.Nodes
		if len(comments) == 0 || (len(comments) == 1 && utf8.RuneCountInString(comments[0].Body) < 3) {
			continue
		}
		item, category := classifyFeedback(comments[0], p.Author.Login)
		if thread.IsResolved {
			category = "resolved"
		}
		item.feedbackThreadContext = &feedbackThreadContext{
			ThreadID: thread.ID, Path: thread.Path, Line: thread.Line, Resolved: thread.IsResolved, Outdated: thread.IsOutdated,
			Replies: make([]feedbackReply, 0, len(comments)-1),
		}
		for _, reply := range comments[1:] {
			item.Replies = append(item.Replies, feedbackReply{Author: reply.Author.Login, Body: reply.Body, URL: reply.URL})
		}
		add(category, item)
	}
	for _, comment := range p.Comments.Nodes {
		if utf8.RuneCountInString(comment.Body) < 3 {
			continue
		}
		item, category := classifyFeedback(comment, p.Author.Login)
		add(category, item)
	}
	count := &snapshot.Summary
	count.High = len(snapshot.Feedback["high"])
	count.Medium = len(snapshot.Feedback["medium"])
	count.Low = len(snapshot.Feedback["low"])
	count.BotComments = len(snapshot.Feedback["bot"])
	count.Resolved = len(snapshot.Feedback["resolved"])
	count.NeedsAttention = count.High + count.Medium
	var action string
	switch {
	case count.High > 0:
		action = "Address high-priority feedback before merge"
	case count.Medium > 0:
		action = "Address medium-priority feedback"
	case count.Low > 0:
		action = "Review low-priority suggestions - ask user which to address"
	}
	if action != "" {
		snapshot.ActionRequired = &action
	}
	return snapshot
}

func newFeedbackItem(author, body, prAuthor string) feedbackItem {
	preview := strings.ReplaceAll(body, "\n", " ")
	count := 0
	for offset := range preview {
		if count == 200 {
			preview = preview[:offset] + "..."
			break
		}
		count++
	}
	return feedbackItem{Author: author, Body: preview, FullBody: body, SelfAuthored: author == prAuthor}
}

func classifyFeedback(comment feedbackComment, prAuthor string) (feedbackItem, string) {
	item := newFeedbackItem(comment.Author.Login, comment.Body, prAuthor)
	item.URL = comment.URL
	item.ReviewBot = feedbackReviewBot.MatchString(item.Author)
	switch {
	case !item.ReviewBot && feedbackInfoBot.MatchString(item.Author):
		return item, "bot"
	case feedbackHigh.MatchString(item.FullBody):
		return item, "high"
	case feedbackLow.MatchString(item.FullBody):
		return item, "low"
	default:
		return item, "medium"
	}
}
