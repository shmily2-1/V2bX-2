package xray

import (
	"errors"
	"fmt"

	"github.com/shmily2-1/V2bX-2/api/panel"
	"github.com/shmily2-1/V2bX-2/conf"
	"github.com/xtls/xray-core/core"
)

type DNSConfig struct {
	Servers []interface{} `json:"servers"`
	Tag     string        `json:"tag"`
}

func (c *Xray) AddNode(tag string, info *panel.NodeInfo, config *conf.Options) error {
	err := updateDNSConfig(info)
	if err != nil {
		return fmt.Errorf("build dns error: %s", err)
	}
	inboundConfig, err := buildInbound(config, info, tag)
	if err != nil {
		return fmt.Errorf("build inbound error: %s", err)
	}
	outBoundConfig, err := buildOutbound(config, tag)
	if err != nil {
		return fmt.Errorf("build outbound error: %s", err)
	}
	c.dispatcher.ManagedNodes.Store(tag, true)
	err = c.addInbound(inboundConfig)
	if err != nil {
		return fmt.Errorf("add inbound error: %s", err)
	}
	err = c.addOutbound(outBoundConfig)
	if err != nil {
		return errors.Join(fmt.Errorf("add outbound error: %s", err), c.removeInbound(tag))
	}
	c.nodeReportMinTrafficBytes[tag] = config.ReportMinTraffic * 1024
	return nil
}

func (c *Xray) addInbound(config *core.InboundHandlerConfig) error {
	// v26.12 builds handlers with the instance's dispatcher; CreateObject and
	// the inbound.Handler interface were removed.
	return c.Server.AddInbound(config)
}

func (c *Xray) addOutbound(config *core.OutboundHandlerConfig) error {
	return c.Server.AddOutbound(config)
}

func (c *Xray) DelNode(tag string) error {
	c.revokeNode(tag)
	err := c.removeInbound(tag)
	if err != nil {
		return fmt.Errorf("remove in error: %s", err)
	}
	err = c.removeOutbound(tag)
	if err != nil {
		return fmt.Errorf("remove out error: %s", err)
	}
	return nil
}

func (c *Xray) removeInbound(tag string) error {
	return c.ihm.RemoveHandler(c.Server.Ctx, tag)
}

func (c *Xray) removeOutbound(tag string) error {
	err := c.ohm.RemoveHandler(c.Server.Ctx, tag)
	return err
}
