package schema

type PurgeFailedResponse struct {
	Message string   `json:"message"`
	Failed  []string `json:"failed"`
}

type OrphanService struct {
	Service string  `json:"service"`
	UserIDs []int32 `json:"user_ids"`
	Error   string  `json:"error,omitempty"`
}

type OrphansResponse struct {
	Services []OrphanService `json:"services"`
}

type PurgeOrphanRequest struct {
	Service      string `json:"service"`
	TargetUserID int32  `json:"target_user_id"`
}
