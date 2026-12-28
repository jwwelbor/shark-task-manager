# Respond to Question {{.key}}

You are the currently routed responder: {{.current_responder}}.

Question summary: {{.summary}}

If the routed responder above is `client` or `council`, do not answer. Only
the person the project is built for answers as `client`, and only a council
session answers as `council`. Say that the Question is waiting for them, and
end without a `QUESTION_RESPONSE_JSON` line.

Otherwise provide a concise, bounded response with an authoritative evidence pointer. Do
not release or transition the Question; the parent loop owns its claim and
workflow lifecycle. End your response with exactly one machine-readable line:

QUESTION_RESPONSE_JSON: {"summary":"your concise response","evidence_pointer":"authoritative/local/path"}

The parent loop, not this worker, validates and persists that handoff before
releasing the lease.
