package Services

import (
	"strings"

	"github.com/frustra/bbcode"
)

// Tags allowed inside [description]; anything else there is shown as literal text.
var tooltipDescriptionTags = map[string]bool{"b": true, "i": true, "u": true}

// compileTooltip renders
//
//	[tooltip][content]visible[/content][description]popup[/description][/tooltip]
//
// as <tooltip-box>visible<tooltip-text hidden>popup</tooltip-text></tooltip-box>.
// The parts may come in any order; anything else directly inside [tooltip] is dropped.
// Without [content] nothing is rendered; without a description only the content is.
func compileTooltip(node *bbcode.BBCodeNode) (*bbcode.HTMLTag, bool) {
	content := tooltipPart(node, "content")
	if content == nil {
		return bbcode.NewHTMLTag(""), false
	}
	trimPartNewlines(content)
	visible := bbcode.NewHTMLTag("")
	for _, child := range content.Children {
		visible.AppendChild(node.Compiler.CompileTree(child))
	}

	description := tooltipPart(node, "description")
	if description == nil || strings.TrimSpace(bbcode.CompileText(description)) == "" {
		return visible, false
	}
	trimPartNewlines(description)
	text := bbcode.NewHTMLTag("")
	text.Name = "tooltip-text"
	text.Attrs["hidden"] = ""
	for _, child := range description.Children {
		text.AppendChild(compileTooltipDescriptionNode(child))
	}

	out := bbcode.NewHTMLTag("")
	out.Name = "tooltip-box"
	out.AppendChild(visible)
	out.AppendChild(text)
	return out, false
}

// tooltipPart returns the first direct child tag of node with the given name, or nil.
func tooltipPart(node *bbcode.BBCodeNode, name string) *bbcode.BBCodeNode {
	for _, child := range node.Children {
		if child.ID == bbcode.OPENING_TAG && child.GetOpeningTag().Name == name {
			return child
		}
	}
	return nil
}

// trimPartNewlines drops line breaks right after the opening and before the closing
// part tag, so a tooltip written over several lines renders no stray <br>.
func trimPartNewlines(part *bbcode.BBCodeNode) {
	if len(part.Children) == 0 {
		return
	}
	if first := part.Children[0]; first.ID == bbcode.TEXT {
		first.Value = strings.TrimLeft(first.Value.(string), "\r\n")
	}
	if last := part.Children[len(part.Children)-1]; last.ID == bbcode.TEXT {
		last.Value = strings.TrimRight(last.Value.(string), "\r\n")
	}
}

// compileTooltipDescriptionNode renders text, line breaks and [b]/[i]/[u];
// any other tag is kept as its literal source with its contents rendered by the same rules.
func compileTooltipDescriptionNode(node *bbcode.BBCodeNode) *bbcode.HTMLTag {
	switch node.ID {
	case bbcode.TEXT:
		out := bbcode.NewHTMLTag(node.Value.(string))
		bbcode.InsertNewlines(out)
		return out
	case bbcode.OPENING_TAG:
		tag := node.GetOpeningTag()
		if tooltipDescriptionTags[tag.Name] {
			out := bbcode.NewHTMLTag("")
			out.Name = tag.Name
			for _, child := range node.Children {
				out.AppendChild(compileTooltipDescriptionNode(child))
			}
			if len(node.Children) == 0 {
				out.AppendChild(bbcode.NewHTMLTag("")) // Compile emits the closing tag only for non-empty tags
			}
			return out
		}
		out := bbcode.NewHTMLTag(tag.Raw)
		for _, child := range node.Children {
			out.AppendChild(compileTooltipDescriptionNode(child))
		}
		if node.ClosingTag != nil {
			out.AppendChild(bbcode.NewHTMLTag(node.ClosingTag.Raw))
		}
		return out
	default: // unmatched closing tag: dropped, as the compiler does elsewhere
		return bbcode.NewHTMLTag("")
	}
}
