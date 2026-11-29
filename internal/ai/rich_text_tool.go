package ai

import "encoding/json"

func richTextWriteTool() ToolDefinition {
	var tool ToolDefinition
	tool.Type = "function"
	tool.Function.Name = "propose_note_updates"
	tool.Function.Description = "Propose title/tags and structured rich-text edits for explicit approval. Read richText node IDs from get_current_note first. replaceText replaces a single editable text node with plain text, preserving surrounding HTML. appendBlock adds a safe block at the document anchor only when appendAllowed. Existing tags, attributes, links, media and unsupported areas cannot be rewritten. Never send a complete HTML content field or invent node IDs. Use multiple appendBlock operations for multiple paragraphs. Nothing is saved now."
	tool.Function.Parameters = json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}},"richTextEdits":{"type":"array","minItems":1,"maxItems":40,"items":{"type":"object","required":["operation","nodeId"],"properties":{"operation":{"type":"string","enum":["replaceText","appendBlock"]},"nodeId":{"type":"string"},"text":{"type":"string","maxLength":20000},"block":{"type":"object","required":["type"],"properties":{"type":{"type":"string","enum":["paragraph","heading","quote","code","bulletList","numberedList"]},"text":{"type":"string","maxLength":20000},"level":{"type":"integer","minimum":1,"maximum":6},"items":{"type":"array","minItems":1,"maxItems":100,"items":{"type":"string","maxLength":20000}}},"additionalProperties":false}},"additionalProperties":false}}},"additionalProperties":false}`)
	return tool
}
