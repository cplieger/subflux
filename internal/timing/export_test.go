package timing

import "bytes"

// Doc is the document c holds, for a WebVTT its SRT conversion.
func (c Cues) Doc() []byte { return c.doc }

// Reparse reads c's document again, in c's encoding.
func Reparse(c Cues) (Cues, error) { return parse(bytes.Clone(c.doc), c.enc) }
