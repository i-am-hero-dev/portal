package service

import "iamhero.dev/internal/runner/model"

// cutDoctor shortens a status with too many doctor lines: refusing the hello would take the
// whole machine offline. One line is left for the protocol warning the hub may add.
func cutDoctor(st *model.Status) {
	limit := model.MaxDoctorLines
	if st.Protocol < model.ProtocolVersion {
		limit--
	}
	kept, cut := model.FitDoctor(st.Doctor, limit)
	st.Doctor, st.DoctorCut = kept, len(cut)
}
