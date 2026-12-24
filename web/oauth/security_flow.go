package oauth

import (
	"crypto/rand"
	"sync"
	"time"
)

type SecurityFlow struct {
	UserUUID, SessionHash, IP string
	Expires                   time.Time
	Attempts                  int
}

var securityFlows = struct {
	sync.Mutex
	States     map[string]SecurityFlow
	Challenges map[string]SecurityFlow
}{States: map[string]SecurityFlow{}, Challenges: map[string]SecurityFlow{}}

const FlowTTL = 5 * time.Minute

func SaveBinding(state string, flow SecurityFlow) bool {
	securityFlows.Lock()
	defer securityFlows.Unlock()
	pruneFlows()
	if len(securityFlows.States) >= 1024 {
		return false
	}
	flow.Expires = time.Now().Add(FlowTTL)
	securityFlows.States[state] = flow
	return true
}
func ConsumeBinding(state string) (SecurityFlow, bool) {
	securityFlows.Lock()
	defer securityFlows.Unlock()
	flow, ok := securityFlows.States[state]
	delete(securityFlows.States, state)
	return flow, ok && flow.Expires.After(time.Now())
}
func NewChallenge(user, ip string) (string, bool) {
	securityFlows.Lock()
	defer securityFlows.Unlock()
	pruneFlows()
	if len(securityFlows.Challenges) >= 1024 {
		return "", false
	}
	token := rand.Text()
	securityFlows.Challenges[token] = SecurityFlow{UserUUID: user, IP: ip, Expires: time.Now().Add(FlowTTL)}
	return token, true
}

// Reserve one bounded attempt. Successful validation later consumes the token;
// a parallel request cannot use a consumed challenge to create another session.
func Challenge(token, ip string) (SecurityFlow, bool) {
	securityFlows.Lock()
	defer securityFlows.Unlock()
	f, ok := securityFlows.Challenges[token]
	if !ok || f.IP != ip || !f.Expires.After(time.Now()) || f.Attempts >= 10 {
		return SecurityFlow{}, false
	}
	f.Attempts++
	securityFlows.Challenges[token] = f
	return f, true
}
func ConsumeChallenge(token string) bool {
	securityFlows.Lock()
	defer securityFlows.Unlock()
	f, ok := securityFlows.Challenges[token]
	delete(securityFlows.Challenges, token)
	return ok && f.Expires.After(time.Now())
}
func pruneFlows() {
	for k, f := range securityFlows.States {
		if !f.Expires.After(time.Now()) {
			delete(securityFlows.States, k)
		}
	}
	for k, f := range securityFlows.Challenges {
		if !f.Expires.After(time.Now()) {
			delete(securityFlows.Challenges, k)
		}
	}
}
