/* A simulated board: runs AVR firmware in simavr for a given simulated time
 * and records what comes out of its serial port and pins.
 *
 *   board FIRMWARE.elf OUT.txt < CONFIG
 *
 * CONFIG lines:  mcu NAME | frequency HZ | seconds S | vcc MV | uart N
 *   analog CHANNEL OFFSET_V AMPLITUDE_V FREQUENCY_HZ
 *   watch PORT BIT | input AT_S HEX
 * OUT lines:  U CYCLE BYTE | P INDEX CYCLE LEVEL | end STATE CYCLE
 */
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <simavr/avr_adc.h>
#include <simavr/avr_ioport.h>
#include <simavr/avr_uart.h>
#include <simavr/sim_avr.h>
#include <simavr/sim_elf.h>

#define MAX_EVENTS 2000000
#define MAX_INPUT 65536

static avr_t *avr;
static FILE *out;
static long events;
static struct { int on; double offset, amplitude, frequency; } analog[8];
static uint8_t input[MAX_INPUT];
static size_t input_len, input_pos;
static double input_at;
static int xon = 1;
static avr_irq_t *uart_irq, *adc_irq;

static void record(const char *kind, long a, avr_cycle_count_t cycle, long b)
{
	if (events++ >= MAX_EVENTS)
		return;
	if (kind[0] == 'P')
		fprintf(out, "P %ld %llu %ld\n", a, (unsigned long long)cycle, b);
	else
		fprintf(out, "U %llu %ld\n", (unsigned long long)cycle, b);
}

static void on_uart(struct avr_irq_t *irq, uint32_t value, void *param)
{
	(void)irq, (void)param;
	record("U", 0, avr->cycle, value & 0xff);
}

static void on_xon(struct avr_irq_t *irq, uint32_t value, void *param) { (void)irq, (void)value, (void)param; xon = 1; }
static void on_xoff(struct avr_irq_t *irq, uint32_t value, void *param) { (void)irq, (void)value, (void)param; xon = 0; }

static void on_pin(struct avr_irq_t *irq, uint32_t value, void *param)
{
	(void)irq;
	record("P", (long)(intptr_t)param, avr->cycle, value ? 1 : 0);
}

/* The converter asks for the voltage at the moment it samples. */
static void on_adc(struct avr_irq_t *irq, uint32_t value, void *param)
{
	(void)irq, (void)value, (void)param;
	double t = (double)avr->cycle / avr->frequency;
	for (int i = 0; i < 8; i++) {
		if (!analog[i].on)
			continue;
		double v = analog[i].offset + analog[i].amplitude * sin(2 * M_PI * analog[i].frequency * t);
		v = fmin(fmax(v, 0), avr->vcc / 1000.0);
		avr_raise_irq(adc_irq + ADC_IRQ_ADC0 + i, (uint32_t)lround(v * 1000));
	}
}

/* Simulated time runs as fast as it can; sleeping costs no real time. */
static void no_sleep(avr_t *a, avr_cycle_count_t n) { (void)a, (void)n; }

static avr_cycle_count_t on_input(avr_t *a, avr_cycle_count_t when, void *param)
{
	(void)param;
	if (input_pos < input_len && xon)
		avr_raise_irq(uart_irq + UART_IRQ_INPUT, input[input_pos++]);
	/* About one character at 115200 baud. */
	return input_pos < input_len ? when + a->frequency / 11520 + 1 : 0;
}

static void quiet(avr_t *a, const int level, const char *format, va_list ap)
{
	(void)a;
	if (level <= LOG_WARNING)
		vfprintf(stderr, format, ap);
}

static int die(const char *why)
{
	fprintf(stderr, "board: %s\n", why);
	return 2;
}

int main(int argc, char **argv)
{
	char line[2 * MAX_INPUT + 64], mcu[64] = "", hex[2 * MAX_INPUT + 1];
	double frequency = 0, seconds = 0, vcc = 5000;
	int uart = 0, watches = 0;
	struct { char port; int bit; } watch[8];

	if (argc != 3)
		return die("usage");
	while (fgets(line, sizeof line, stdin)) {
		int ch;
		double a, b, c;
		if (sscanf(line, "mcu %63s", mcu) == 1 || sscanf(line, "frequency %lf", &frequency) == 1 ||
		    sscanf(line, "seconds %lf", &seconds) == 1 || sscanf(line, "vcc %lf", &vcc) == 1 || sscanf(line, "uart %d", &uart) == 1)
			continue;
		if (sscanf(line, "analog %d %lf %lf %lf", &ch, &a, &b, &c) == 4 && ch >= 0 && ch < 8) {
			analog[ch].on = 1, analog[ch].offset = a, analog[ch].amplitude = b, analog[ch].frequency = c;
		} else if (watches < 8 && sscanf(line, "watch %c %d", &watch[watches].port, &watch[watches].bit) == 2) {
			watches++;
		} else if (sscanf(line, "input %lf %s", &input_at, hex) == 2) {
			for (size_t i = 0; hex[i] && hex[i + 1] && input_len < MAX_INPUT; i += 2) {
				unsigned v;
				if (sscanf(hex + i, "%2x", &v) != 1)
					return die("bad input");
				input[input_len++] = v;
			}
		} else {
			return die("bad configuration line");
		}
	}
	avr_global_logger_set(quiet);
	elf_firmware_t fw;
	memset(&fw, 0, sizeof fw);
	if (elf_read_firmware(argv[1], &fw))
		return die("the firmware could not be read");
	/* The run decides these, not a section in the file. */
	fw.tracename[0] = 0;
	fw.tracecount = 0;
	fw.command_register_addr = fw.console_register_addr = 0;
	fw.frequency = (uint32_t)frequency;
	fw.vcc = fw.avcc = fw.aref = (uint32_t)vcc;
	avr = avr_make_mcu_by_name(mcu);
	if (!avr)
		return die("the simulator does not know this processor");
	avr_init(avr);
	avr_load_firmware(avr, &fw);
	avr->frequency = (uint32_t)frequency;
	avr->vcc = avr->avcc = avr->aref = (uint32_t)vcc;
	avr->sleep = no_sleep;
	avr->log = LOG_WARNING;
	out = fopen(argv[2], "w");
	if (!out)
		return die("cannot write the record");

	char name = (char)('0' + uart);
	uart_irq = avr_io_getirq(avr, AVR_IOCTL_UART_GETIRQ(name), 0);
	if (uart_irq) {
		uint32_t flags = 0;
		avr_ioctl(avr, AVR_IOCTL_UART_SET_FLAGS(name), &flags);
		avr_irq_register_notify(uart_irq + UART_IRQ_OUTPUT, on_uart, NULL);
		avr_irq_register_notify(uart_irq + UART_IRQ_OUT_XON, on_xon, NULL);
		avr_irq_register_notify(uart_irq + UART_IRQ_OUT_XOFF, on_xoff, NULL);
		if (input_len)
			avr_cycle_timer_register(avr, (avr_cycle_count_t)(input_at * frequency) + 1, on_input, NULL);
	} else {
		fprintf(stderr, "board: this processor has no serial port %d\n", uart);
	}
	adc_irq = avr_io_getirq(avr, AVR_IOCTL_ADC_GETIRQ, 0);
	if (adc_irq)
		avr_irq_register_notify(adc_irq + ADC_IRQ_OUT_TRIGGER, on_adc, NULL);
	for (int i = 0; i < watches; i++) {
		avr_irq_t *irq = avr_io_getirq(avr, AVR_IOCTL_IOPORT_GETIRQ(watch[i].port), watch[i].bit);
		if (!irq)
			return die("this processor does not have a watched pin");
		avr_irq_register_notify(irq, on_pin, (void *)(intptr_t)i);
	}

	avr_cycle_count_t end = (avr_cycle_count_t)(seconds * frequency), step = end / 50 + 1, next = step;
	int state = cpu_Running;
	while (avr->cycle < end) {
		state = avr_run(avr);
		if (state == cpu_Done || state == cpu_Crashed)
			break;
		if (avr->cycle >= next) {
			printf("@@progress %.3f simulating\n", 0.2 + 0.7 * (double)avr->cycle / (double)end);
			fflush(stdout);
			next += step;
		}
	}
	if (state == cpu_Crashed)
		fprintf(stderr, "board: crashed at program address 0x%lx\n", (unsigned long)avr->pc);
	fprintf(out, "end %s %llu\n", state == cpu_Crashed ? "crashed" : state == cpu_Done ? "done" : "running", (unsigned long long)avr->cycle);
	if (fclose(out))
		return die("cannot write the record");
	if (events > MAX_EVENTS)
		fprintf(stderr, "board: only the first %d events were kept\n", MAX_EVENTS);
	return 0;
}
