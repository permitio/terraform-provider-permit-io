package email_templates

import (
	"reflect"
	"testing"
)

// TestModelFromAPIMessagesOrderIndependent checks that modelFromAPI reads the API's
// messages array into the same map whatever order the array is in, so a template
// whose messages the API returns in another order draws no diff.
func TestModelFromAPIMessagesOrderIndependent(t *testing.T) {
	messages := []emailTemplateMessage{
		{MessageType: "approval_flows_deny", MessageContent: "Denied"},
		{MessageType: "approval_flows_approve", MessageContent: "Approved"},
		{MessageType: "approval_flows_request", MessageContent: "Requested"},
	}
	reversed := []emailTemplateMessage{messages[2], messages[1], messages[0]}

	forward := modelFromAPI(EmailTemplateRead{TemplateType: "approval_flows", Messages: messages})
	backward := modelFromAPI(EmailTemplateRead{TemplateType: "approval_flows", Messages: reversed})

	if !forward.Messages.Equal(backward.Messages) {
		t.Errorf("modelFromAPI depends on message order:\n forward  = %v\n backward = %v",
			forward.Messages, backward.Messages)
	}

	var got map[string]string
	if diags := forward.Messages.ElementsAs(t.Context(), &got, false); diags.HasError() {
		t.Fatalf("reading the messages map: %v", diags)
	}
	want := map[string]string{
		"approval_flows_deny":    "Denied",
		"approval_flows_approve": "Approved",
		"approval_flows_request": "Requested",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("messages = %v, want %v", got, want)
	}
}
