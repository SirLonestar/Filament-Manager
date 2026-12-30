package tag

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ebfe/scard"
)

// PCSCReaders lists the connected readers.
func PCSCReaders() []string {
	ctx, err := scard.EstablishContext()
	if err != nil { // Windows runs the service only while a reader is connected.
		return nil
	}
	defer ctx.Release()
	return listReaders(ctx)
}

func listReaders(ctx *scard.Context) []string {
	all, err := ctx.ListReaders()
	if err != nil {
		return nil
	}
	var names []string
	for _, name := range all {
		if !strings.Contains(strings.ToUpper(name), " SAM") {
			names = append(names, name)
		}
	}
	return names
}

// withCard runs f on the first reader that holds an NFC-V tag. An empty name allows every reader.
func withCard(reader string, f func(transmitter, string) error) error {
	ctx, err := scard.EstablishContext()
	if err != nil {
		return fmt.Errorf("%w. Bitte einen PC/SC-Reader anschließen", ErrNoReader)
	}
	defer ctx.Release()
	names := listReaders(ctx)
	if len(names) == 0 {
		return fmt.Errorf("%w. Bitte einen PC/SC-Reader anschließen", ErrNoReader)
	}
	result := fmt.Errorf("%w. Der Reader muss NFC-V (ISO 15693) unterstützen", ErrNoTag)
	found := false
	for _, name := range names {
		if reader != "" && name != reader {
			continue
		}
		found = true
		card, err := ctx.Connect(name, scard.ShareShared, scard.ProtocolAny)
		if err != nil {
			continue
		}
		err = f(card, name)
		card.Disconnect(scard.LeaveCard)
		if !errors.Is(err, errNotNFCV) {
			return err
		}
		result = err // Another reader, such as one for ID cards, may hold a different card.
	}
	if !found {
		return fmt.Errorf("%w: „%s“ ist nicht angeschlossen", ErrNoReader, reader)
	}
	return result
}
