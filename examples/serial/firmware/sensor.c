/* A temperature sensor on an Arduino Uno (ATmega328P, 16 MHz).
 *
 * A TMP36 on analog pin 0 gives 0.5 V at 0 degC and 10 mV more per degree.
 * Every 100 ms the board converts it with the internal 1.1 V reference and
 * prints the temperature on the serial port at 115200 baud:
 *
 *     temp=25.02degC
 *
 * The LED on pin B5 changes with each reading. Sending "?" makes the board
 * print its firmware version. After READINGS readings the board stops.
 */
#include <avr/interrupt.h>
#include <avr/io.h>
#include <avr/sleep.h>
#include <stdint.h>
#include <stdio.h>

#ifndef READINGS
#define READINGS 100
#endif

static volatile uint8_t due;

ISR(TIMER1_COMPA_vect) { due = 1; }

static int put(char c, FILE *f)
{
	(void)f;
	loop_until_bit_is_set(UCSR0A, UDRE0);
	UDR0 = c;
	return 0;
}

static FILE serial = FDEV_SETUP_STREAM(put, NULL, _FDEV_SETUP_WRITE);

static uint16_t convert(void)
{
	ADCSRA |= _BV(ADSC);
	loop_until_bit_is_clear(ADCSRA, ADSC);
	return ADC;
}

int main(void)
{
	DDRB = _BV(PB5);

	/* 115200 baud: 16 MHz / (8 * (16 + 1)) = 117647, 2.1 % fast. */
	UCSR0A = _BV(U2X0);
	UBRR0 = 16;
	UCSR0B = _BV(TXEN0) | _BV(RXEN0);
	stdout = &serial;

	/* Internal 1.1 V reference, channel 0, 16 MHz / 128 = 125 kHz. */
	ADMUX = _BV(REFS1) | _BV(REFS0);
	ADCSRA = _BV(ADEN) | _BV(ADPS2) | _BV(ADPS1) | _BV(ADPS0);

	/* 16 MHz / 64 / 25000 = 10 Hz. */
	TCCR1B = _BV(WGM12) | _BV(CS11) | _BV(CS10);
	OCR1A = 24999;
	TIMSK1 = _BV(OCIE1A);
	set_sleep_mode(SLEEP_MODE_IDLE);
	sei();

	for (uint16_t n = 0; n < READINGS;) {
		if (bit_is_set(UCSR0A, RXC0) && UDR0 == '?')
			printf("version=%d\n", 1);
		if (!due)
			continue;
		due = 0;
		n++;
		uint16_t code = convert();
		PORTB ^= _BV(PB5);
		/* Hundredths of a degree: (code * 1100 mV / 1024 - 500 mV) * 10. */
		int32_t t = (int32_t)code * 110000L / 1024 - 50000L;
		t /= 10;
		printf("temp=%s%ld.%02lddegC\n", t < 0 ? "-" : "", (t < 0 ? -t : t) / 100, (t < 0 ? -t : t) % 100);
	}
	loop_until_bit_is_set(UCSR0A, UDRE0);
	/* Sleeping with interrupts off ends the simulation. */
	cli();
	sleep_enable();
	sleep_cpu();
	for (;;)
		;
}
