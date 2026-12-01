package flow

import "encoding/json"

// ReferenceYAMLJSONBytes lowers the authoring forms accepted when computing a
// reference. Other YAML documents retain the workflow reader's generic form.
func ReferenceYAMLJSONBytes(data []byte) ([]byte, error) {
	value, err := Parse(data, "yaml")
	if err != nil {
		return nil, err
	}
	if object, ok := value.(map[string]any); ok {
		switch object["authoring"] {
		case StepAuthoringVersion, StepSessionAuthoringVersion:
			value, err = lowerStepAuthoring(object)
		case WorkflowAuthoringVersion, WorkflowOwnerAuthoringVersion:
			value, err = lowerWorkflowAuthoring(object)
		default:
			if _, marked := object["authoring"]; marked {
				return nil, problem("unsupported_authoring", "/authoring", "workflow authoring version is not supported")
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
